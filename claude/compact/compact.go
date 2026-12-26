// Package compact is the program hark-claude-compact. It compacts a session with Claude Code's own /compact, on a
// copy of its Claude Code session, and hands the copy over with what any client of hark can do.
package compact

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"hark/claude"
	"hark/client"
	"hark/runner/bash"
	"hark/runner/protocol"
	"hark/settings"
)

const (
	timeLimit = 15 * time.Minute
	// exitGrace is how long claude gets to exit by itself, as it saves the copy while it does.
	exitGrace = 10 * time.Second
)

func Main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if slices.ContainsFunc(args, func(arg string) bool { return arg == "-h" || arg == "-help" || arg == "--help" }) {
		fmt.Fprint(stdout, help)
		return 0
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintf(stderr, "error: want one argument, the session's ID\n\n%s", help)
		return 2
	}
	done, err := compact(ctx, args[0])
	if err == nil {
		err = json.MarshalWrite(stdout, done)
		fmt.Fprintln(stdout)
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

// compacted is what the program prints, and all that hark is told of the compaction but for its own session ID.
type compacted struct {
	SessionID        string         `json:"sessionId"`
	RuntimeSessionID string         `json:"runtimeSessionId"`
	UpTo             int64          `json:"upTo"`
	Usage            protocol.Usage `json:"usage"`
	CostUSD          float64        `json:"costUsd"`
	Position         int64          `json:"position"`
}

// compact hands the copy over last, so whatever fails before leaves the session as it was.
func compact(ctx context.Context, id string) (compacted, error) {
	runID := os.Getenv("HARK_RUN_ID")
	if runID == "" {
		return compacted{}, errors.New("hark's server starts this program: use hark session compact ID")
	}
	configFile, maxOutput, err := given()
	if err != nil {
		return compacted{}, err
	}
	server, err := client.ServerAddress(os.Getenv)
	if err != nil {
		return compacted{}, err
	}
	c, err := client.New(server, client.CompactProgram, os.Getenv("HARK_SESSION_TOKEN"), os.Getenv("HARK_SERVER_TOKEN"))
	if err != nil {
		return compacted{}, err
	}
	started, err := ownStart(ctx, c, id, runID)
	if err != nil {
		return compacted{}, err
	}
	session, err := c.Session(ctx, id)
	switch {
	case err != nil:
		return compacted{}, err
	case session.Status == "killed" || session.Status == "archived":
		return compacted{}, fmt.Errorf("session %s is %s", id, session.Status)
	case session.Runtime != claude.RuntimeName:
		return compacted{}, fmt.Errorf("the %s runtime can't compact a session: %s is only for %s", session.Runtime, client.CompactProgram, claude.RuntimeName)
	case session.RuntimeSession.ID == "":
		return compacted{}, fmt.Errorf("session %s has nothing new to compact: the model has answered no turn since it was created, or since its context was last compacted or replaced", id)
	}
	runtime, err := launcher(configFile, maxOutput)
	if err != nil {
		return compacted{}, err
	}
	done := compacted{SessionID: id, UpTo: session.RuntimeSession.UpTo}
	if err := compactCopy(ctx, runtime, session, &done); err != nil {
		return compacted{}, err
	}
	// Someone chose the replacement after this began, and it would take the replacement's place.
	replaced := false
	err = stream(ctx, c, "/sessions/"+url.PathEscape(id)+"/events?type=context-replaced&since="+strconv.FormatInt(started, 10), func(client.Event) error {
		replaced = true
		return nil
	})
	if err != nil {
		return compacted{}, err
	}
	if replaced {
		return compacted{}, errors.New("the session's context was replaced during the compaction")
	}
	answer, err := c.Call(ctx, http.MethodPost, "/sessions/"+url.PathEscape(id)+"/context", map[string]any{
		"upTo":             done.UpTo,
		"runtimeSessionId": done.RuntimeSessionID,
		"usage":            done.Usage,
		"costUsd":          done.CostUSD,
	})
	if err != nil {
		return compacted{}, err
	}
	var recorded struct {
		Position int64 `json:"position"`
	}
	err = json.Unmarshal(answer, &recorded)
	done.Position = recorded.Position
	return done, err
}

// ownStart is the log position at which hark started this run, which has to be one that compacts the session it waits
// for: only then does no turn run as it starts, and do others see it. It fails while a compaction that was asked for
// earlier hasn't ended. Of two that start at once both read the same order, so exactly one goes on.
func ownStart(ctx context.Context, c *client.Client, id, runID string) (int64, error) {
	type run struct {
		id      string
		started int64
	}
	var open []run
	err := stream(ctx, c, "/sessions/"+url.PathEscape(id)+"/events?type=run-requested,run-started,run-ended", func(e client.Event) error {
		var data struct {
			RunID   string   `json:"runId"`
			Command []string `json:"command"`
		}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return err
		}
		i := slices.IndexFunc(open, func(r run) bool { return r.id == data.RunID })
		switch {
		case e.Name() == "run-requested" && slices.Equal(data.Command, client.CompactCommand(id)):
			open = append(open, run{id: data.RunID})
		case e.Name() == "run-started" && i >= 0:
			open[i].started = e.Position
		case e.Name() == "run-ended" && i >= 0:
			open = slices.Delete(open, i, i+1)
		}
		return nil
	})
	i := slices.IndexFunc(open, func(r run) bool { return r.id == runID })
	switch {
	case err != nil:
		return 0, err
	case i < 0:
		return 0, fmt.Errorf("this command isn't one that compacts session %s once its turn has ended: use hark session compact %s", id, id)
	case i > 0:
		return 0, fmt.Errorf("session %s is already being compacted", id)
	}
	return open[0].started, nil
}

func stream(ctx context.Context, c *client.Client, path string, event func(client.Event) error) error {
	return c.Stream(ctx, path, func(frame client.Frame) error {
		var e client.Event
		if err := json.Unmarshal([]byte(frame.Data), &e); err != nil {
			return err
		}
		return event(e)
	})
}

// launcher launches claude as the server's hark-claude does, from the same settings and environment: any difference in
// what claude is given could make the copy miss the prompt cache, and pay for the whole conversation again.
func launcher(configFile string, maxOutput int64) (*claude.Runtime, error) {
	// hark puts its own directory first on the PATH of the commands it runs, but not on claude's.
	path := filepath.SplitList(os.Getenv("PATH"))
	if i := slices.IndexFunc(path, holdsHark); i >= 0 {
		if err := os.Setenv("PATH", strings.Join(slices.Delete(path, i, i+1), string(os.PathListSeparator))); err != nil {
			return nil, err
		}
	}
	cfg, err := claude.Load(configFile, claude.Config{MaxOutput: maxOutput})
	if err != nil {
		return nil, err
	}
	return claude.New(cfg), nil
}

// given is what the server gives a run: its hark.toml, empty when it had none, and its limit of a command's output. One
// from before hark-claude, still running after an update, gives only the file's path, also when there is none, so the
// limit is read from there. Contexts would fill up if nothing could be compacted until it is restarted.
func given() (configFile string, maxOutput int64, err error) {
	configFile = os.Getenv("HARK_CONFIG")
	if limit := os.Getenv(bash.MaxOutputVariable); limit != "" {
		maxOutput, err = strconv.ParseInt(limit, 10, 64)
		return configFile, maxOutput, err
	}
	if configFile == "" {
		return "", 0, errors.New("the hark server is older than this program: it has to be restarted")
	}
	if _, err := os.Stat(configFile); errors.Is(err, fs.ErrNotExist) {
		return "", bash.DefaultMaxOutput, nil
	}
	var keys struct {
		Middleware any    `toml:"middleware"`
		MaxOutput  string `toml:"max-output"`
	}
	file, err := settings.Read(configFile, true)
	if err == nil {
		err = file.Table("bash", &keys, "middleware")
	}
	if err != nil || keys.MaxOutput == "" {
		return configFile, bash.DefaultMaxOutput, err
	}
	maxOutput, err = bash.ParseSize(keys.MaxOutput)
	return configFile, maxOutput, err
}

func holdsHark(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "hark"))
	return err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0
}

// compactCopy relies on how Claude Code compacts, as seen with 2.1.354:
//   - A user message that is only /compact runs the command when it is sent as typed. Otherwise the model gets it as
//     text: a normal, paid turn.
//   - A status line with compact_result success and a compact_boundary line say that it compacted. The result proves
//     nothing: with no messages to compact it is a success too, and says so only in its text.
//   - Once claude has exited, the copy can be resumed and continues from the summary.
//
// A copy whose compaction didn't finish is never handed over: what it holds is unknown.
func compactCopy(ctx context.Context, runtime *claude.Runtime, session client.Session, done *compacted) (err error) {
	ctx, cancel := context.WithTimeout(ctx, timeLimit)
	defer cancel()
	defer func() {
		switch {
		case err == nil:
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			err = fmt.Errorf("claude did not compact the session within %s", timeLimit)
		case ctx.Err() != nil:
			err = errors.New("the compaction was stopped")
		}
	}()
	copied, err := runtime.Copy(ctx, protocol.Session{
		SessionID:    session.SessionID,
		Model:        session.Model,
		Effort:       session.Effort,
		Cwd:          session.Cwd,
		SystemPrompt: session.SystemPrompt,
		Resume:       protocol.Resume{RuntimeSessionID: session.RuntimeSession.ID},
	})
	if err != nil {
		return err
	}
	if err := send(ctx, copied, done); err != nil {
		copied.Close(0)
		return err
	}
	return copied.Close(exitGrace)
}

func send(ctx context.Context, copied *claude.Copy, done *compacted) error {
	if err := copied.Send("/compact"); err != nil {
		return err
	}
	var succeeded, boundary bool
	for {
		line, err := copied.Next(ctx)
		if err != nil {
			return err
		}
		switch {
		case line.Type == "system" && line.Subtype == "status":
			var status struct {
				CompactResult string `json:"compact_result"`
			}
			if json.Unmarshal(line.Raw, &status) == nil && status.CompactResult != "" {
				succeeded = status.CompactResult == "success"
			}
		case line.Type == "system" && line.Subtype == "compact_boundary":
			boundary = true
		}
		result := line.Result
		if result == nil {
			continue
		}
		said := strings.TrimSpace(result.Text)
		switch {
		case len(result.Errors) > 0:
			return errors.New(strings.Join(result.Errors, "\n"))
		case (!succeeded || !boundary) && said != "":
			return errors.New("Claude Code did not compact the session: " + said)
		case !succeeded || !boundary:
			return errors.New("Claude Code did not compact the session and gave no reason")
		case result.SessionID != copied.ID():
			return errors.New("Claude Code did not copy the session under the ID it was given")
		}
		done.RuntimeSessionID, done.Usage = copied.ID(), result.Usage
		if result.CostUSD != nil {
			done.CostUSD = *result.CostUSD
		}
		return nil
	}
}
