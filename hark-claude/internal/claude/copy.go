package claude

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"
	"uuid"

	runner "github.com/david/hark/hark-runner"
	"github.com/david/hark/hark-runner/protocol"
)

// Copy is a Claude session made from another one, for a program that changes it and then hands it over. It is launched
// exactly as a turn's claude is, by the same code, so its requests read the original's prompt cache; the original stays
// as it is. It runs no command.
type Copy struct {
	s     *session
	p     *proc
	id    string
	turn  *turn
	tr    *translator
	lines []line
}

// Copy starts a copy of the Claude session in spec.Resume.
func (r *Runtime) Copy(ctx context.Context, spec protocol.Session) (*Copy, error) {
	original := spec.Resume.RuntimeSessionID
	if !r.hasTranscript(original) {
		return nil, errors.New("Claude Code has no transcript of the session to copy")
	}
	c := &Copy{s: &session{rt: r, spec: spec, host: noHost{}}, id: uuid.NewV7().String()}
	p, err := c.s.startProc(ctx, r, start{sessionID: c.id, forkOf: original})
	if err != nil {
		return nil, err
	}
	c.p = p
	return c, nil
}

func (c *Copy) ID() string {
	return c.id
}

// Send sends a text as if it was typed into Claude Code, so a slash command runs. A turn's messages are never sent so.
func (c *Copy) Send(text string) error {
	c.turn = &turn{inbox: newInbox(), done: make(chan struct{})}
	c.tr = newTranslator(c.s.spec.Model)
	c.s.mu.Lock()
	c.s.turn = c.turn
	c.s.mu.Unlock()
	if err := c.p.write(userLine{Type: "user", Message: userMessage{Role: "user", Content: []contentBlock{{Type: "text", Text: text}}}}); err != nil {
		return fmt.Errorf("writing to claude failed: %w", err)
	}
	return nil
}

// Line is one that claude wrote after a Send, the last of them with a Result.
type Line struct {
	Type, Subtype string
	Raw           []byte
	Result        *Result
}

// Result says how what was sent ended: with errors, worded as those of a turn, or with a text, what it used and its
// cost, nil when claude doesn't say.
type Result struct {
	Errors    []string
	SessionID string
	Text      string
	Usage     protocol.Usage
	CostUSD   *float64
}

// Next waits for the next line. It fails when claude exits, or ctx ends.
func (c *Copy) Next(ctx context.Context) (Line, error) {
	for {
		for len(c.lines) > 0 {
			l := c.lines[0]
			c.lines = c.lines[1:]
			if l.barrier != nil {
				close(l.barrier)
				continue
			}
			return c.read(l)
		}
		exited := false
		select {
		case <-c.turn.inbox.signal:
		case <-c.p.done:
			exited = true
		case <-ctx.Done():
			return Line{}, ctx.Err()
		}
		if c.lines = c.turn.inbox.take(); exited && len(c.lines) == 0 {
			return Line{}, errors.New(c.p.failure("claude exited"))
		}
	}
}

func (c *Copy) read(l line) (Line, error) {
	read := Line{Type: l.Type, Subtype: l.Subtype, Raw: l.raw}
	if l.Type != "result" {
		c.tr.translate(l)
		return read, nil
	}
	read.Result = &Result{}
	for _, e := range c.tr.result(l.raw) {
		if e.Type == runner.TurnResult {
			read.Result.Errors = e.Errors
		}
	}
	var said struct {
		SessionID string `json:"session_id"`
		Text      string `json:"result"`
	}
	var err error
	read.Result.Usage, read.Result.CostUSD, err = sinceLastResult(l.raw)
	if err := errors.Join(err, json.Unmarshal(l.raw, &said)); err != nil && len(read.Result.Errors) == 0 {
		return Line{}, fmt.Errorf("claude's result could not be read: %w", err)
	}
	read.Result.SessionID, read.Result.Text = said.SessionID, said.Text
	return read, nil
}

// Close has claude exit, which is when it saves the last of the session, and waits up to grace before it stops it. It
// fails when claude left no transcript, as the copy can't be resumed then.
func (c *Copy) Close(grace time.Duration) error {
	if c.turn != nil {
		c.s.endTurn(c.turn)
		c.turn = nil
	}
	c.p.stop(grace)
	if !c.s.rt.hasTranscript(c.id) {
		return errors.New("Claude Code did not save the copy of the session")
	}
	return nil
}

// noHost keeps the bash tool in the copy's requests, which its cache needs, and refuses to run anything.
type noHost struct{}

func (noHost) Bash(context.Context, protocol.BashCall) (protocol.BashResult, error) {
	return protocol.BashResult{}, errors.New("no command runs in a copy of the session")
}

func (noHost) Started(int) {}
