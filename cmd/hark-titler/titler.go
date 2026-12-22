package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"
	"unicode"
	"unicode/utf8"

	"hark/client"
	"hark/settings"
)

const (
	maxTitle       = 200
	maxMessage     = 500
	maxMessages    = 16
	llmTimeout     = 2 * time.Minute
	historyTypes   = "turn-ended,message-received,session-titled"
	turnEndedQuery = "/events?type=turn-ended"
)

type titler struct {
	c        *client.Client
	llm      string
	schedule []int
	prompt   *template.Template
	state    string
	out, log io.Writer
}

type promptData struct {
	Title    string
	Messages string
	Turn     int
}

func (t *titler) run(ctx context.Context) error {
	since, err := t.start(ctx)
	if err != nil {
		return err
	}
	return t.c.Follow(ctx, turnEndedQuery, since, func(e client.Event) error {
		if err := t.handle(ctx, e); err != nil {
			return err
		}
		return t.save(e.Position)
	}, func(state client.State, err error) {
		if state == client.Reconnecting {
			fmt.Fprintf(t.log, "hark-titler: reconnecting: %v\n", err)
		}
	})
}

// With no saved position it starts at the log's end, so past sessions' turns are never titled.
func (t *titler) start(ctx context.Context) (int64, error) {
	data, err := os.ReadFile(t.state)
	if err == nil {
		position, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
		if err != nil || position < 0 {
			return 0, fmt.Errorf("the state file %s holds no position: %q", t.state, data)
		}
		return position, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	var head int64
	err = t.c.Stream(ctx, turnEndedQuery+"&since=0", func(frame client.Frame) error {
		if position, err := strconv.ParseInt(frame.ID, 10, 64); err == nil {
			head = max(head, position)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return head, t.save(head)
}

func (t *titler) save(position int64) error {
	if err := os.MkdirAll(filepath.Dir(t.state), 0o700); err != nil {
		return err
	}
	tmp := t.state + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.FormatInt(position, 10)+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, t.state)
}

type history struct {
	turns         int
	messages      []string
	title         string
	titledBy      string
	titlePosition int64
}

// The turn's number and its messages come from the events up to its end; the title is the latest, so one set since
// is never overwritten.
func (t *titler) history(ctx context.Context, id string, upTo int64) (history, error) {
	var h history
	err := t.c.Stream(ctx, "/sessions/"+url.PathEscape(id)+"/events?type="+historyTypes, func(frame client.Frame) error {
		var e client.Event
		if err := json.Unmarshal([]byte(frame.Data), &e); err != nil {
			return err
		}
		switch e.Name() {
		case "turn-ended":
			var data struct {
				Reason string `json:"reason"`
			}
			if err := json.Unmarshal(e.Data, &data); err != nil {
				return err
			}
			if data.Reason == "completed" && e.Position <= upTo {
				h.turns++
			}
		case "message-received":
			var data struct {
				From string `json:"from"`
				Text string `json:"text"`
			}
			if err := json.Unmarshal(e.Data, &data); err != nil {
				return err
			}
			if data.From == "user" && e.Position <= upTo {
				h.messages = append(h.messages, data.Text)
			}
		case "session-titled":
			var data struct {
				Title string `json:"title"`
			}
			var meta struct {
				Client string `json:"client"`
			}
			if err := json.Unmarshal(e.Data, &data); err != nil {
				return err
			}
			if err := json.Unmarshal(e.Metadata, &meta); err != nil {
				return err
			}
			h.title, h.titledBy, h.titlePosition = data.Title, meta.Client, e.Position
		}
		return nil
	})
	return h, err
}

func (h history) ours() bool {
	return h.titlePosition == 0 || h.titledBy == label
}

// A failure of the model or of one session is logged and skipped; a failed request to the server is returned, so
// the titler exits and resumes from the saved position.
func (t *titler) handle(ctx context.Context, e client.Event) error {
	var ended struct {
		SessionID string `json:"sessionId"`
		Reason    string `json:"reason"`
	}
	if err := json.Unmarshal(e.Data, &ended); err != nil {
		t.logf("event %d: %v", e.Position, err)
		return nil
	}
	if ended.Reason != "completed" {
		return nil
	}
	id := ended.SessionID
	session, err := t.c.Session(ctx, id)
	var status *client.StatusError
	if errors.As(err, &status) && status.Code == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if session.Status == "killed" || session.Status == "archived" {
		return nil
	}
	h, err := t.history(ctx, id, e.Position)
	if err != nil {
		return err
	}
	if !slices.Contains(t.schedule, h.turns) || !h.ours() || len(h.messages) == 0 {
		return nil
	}
	var prompt bytes.Buffer
	if err := t.prompt.Execute(&prompt, promptData{Title: h.title, Messages: messages(h.messages), Turn: h.turns}); err != nil {
		t.logf("session %s turn %d: the prompt: %v", id, h.turns, err)
		return nil
	}
	out, err := t.ask(ctx, prompt.Bytes())
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		t.logf("session %s turn %d: --llm: %v", id, h.turns, err)
		return nil
	}
	title := sanitize(out)
	if title == "" {
		t.logf("session %s turn %d: --llm printed no title", id, h.turns)
		return nil
	}
	if title == h.title {
		return nil
	}
	// The model took a while: a title someone set meanwhile wins.
	now, err := t.history(ctx, id, e.Position)
	if err != nil {
		return err
	}
	if now.titlePosition != h.titlePosition {
		return nil
	}
	if _, err := t.c.Call(ctx, http.MethodPost, "/sessions/"+url.PathEscape(id)+"/title", map[string]string{"title": title}); err != nil {
		if errors.As(err, &status) && status.Code < 500 {
			t.logf("session %s turn %d: %v", id, h.turns, err)
			return nil
		}
		return err
	}
	line, err := json.Marshal(struct {
		SessionID string `json:"sessionId"`
		Turn      int    `json:"turn"`
		Title     string `json:"title"`
	}{id, h.turns, title})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(t.out, "%s\n", line)
	return err
}

func (t *titler) logf(format string, args ...any) {
	fmt.Fprintf(t.log, "hark-titler: "+format+"\n", args...)
}

func (t *titler) ask(ctx context.Context, prompt []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, llmTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", t.llm)
	cmd.Stdin = bytes.NewReader(prompt)
	cmd.Stderr = t.log
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == "HARK_SERVER_TOKEN" || name == "HARK_SESSION_TOKEN" || name == settings.CredentialsDirectory
	})
	out, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("timed out after %s", llmTimeout)
	}
	return string(out), err
}

func messages(all []string) string {
	if len(all) > maxMessages {
		all = append([]string{all[0]}, all[len(all)-maxMessages+1:]...)
	}
	var b strings.Builder
	for i, text := range all {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "<message>\n%s\n</message>", cut(strings.TrimSpace(text), maxMessage))
	}
	return b.String()
}

func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func sanitize(out string) string {
	var line string
	for l := range strings.SplitSeq(strings.ToValidUTF8(out, ""), "\n") {
		if line = strings.TrimSpace(l); line != "" {
			break
		}
	}
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, line)
	line = strings.Trim(line, " \"'`“”‘’")
	line = strings.TrimSpace(strings.TrimSuffix(line, "."))
	return strings.TrimSpace(string([]rune(line)[:min(utf8.RuneCountInString(line), maxTitle)]))
}
