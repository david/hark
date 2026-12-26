package runner

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"hark/runner/protocol"
)

// Main is the program of a runner, run as PROGRAM runner. It serves the server whose Start is on stdin until that stops it
// or is gone for too long. program is its name, for errors, and open gives the runtime that a Start asks for. What open
// fails with is the first turn's error, and in the session's log for good, so it must hold no secret.
func Main(program string, open func(protocol.Start, *slog.Logger) (Runtime, error), stdin io.Reader, stderr io.Writer) error {
	name()
	// The one that reads its log may go away with the server, and that must not end the runner.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	data, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	start, runtime, err := read(data, program, open, log)
	if err != nil {
		return err
	}
	return Run(context.Background(), start, runtime, os.Environ(), log, newServer(start))
}

// name is what the process is listed as: the server runs hark as /proc/self/exe, and it would be "exe".
func name() { os.WriteFile("/proc/self/comm", []byte("hark-runner"), 0) }

// refusalPatience is how long a runner that refuses its start goes on without a server.
const refusalPatience = time.Minute

// read fails only when there is no server to tell that the start is no use.
func read(data []byte, program string, open func(protocol.Start, *slog.Logger) (Runtime, error), log *slog.Logger) (protocol.Start, Runtime, error) {
	var start protocol.Start
	if err := protocol.Decode(data, &start.Contact); err != nil || start.ID == "" || start.Secret == "" || start.Socket == "" {
		return start, nil, errors.New("only the hark server starts this: it had no start that can be read on its stdin")
	}
	err := protocol.Check(program+" "+protocol.Command, start.Protocol)
	if err == nil {
		err = decodeStart(data, &start)
	}
	var runtime Runtime
	if err == nil {
		runtime, err = open(start, log)
	}
	if err != nil {
		log.Error("a runner refuses its start", "err", err)
		return protocol.Start{Contact: start.Contact, PatienceMs: refusalPatience.Milliseconds()}, Refusing(err), nil
	}
	return start, runtime, nil
}

func decodeStart(data []byte, start *protocol.Start) error {
	if err := protocol.Decode(data, start); err != nil {
		return fmt.Errorf("the start from the hark server can't be read%s", Where(err))
	}
	return nil
}

// Where says no more of a decoding error than its place: the value there may be a secret, and this ends up in the log.
func Where(err error) string {
	if at := (*json.SemanticError)(nil); errors.As(err, &at) && at.JSONPointer != "" {
		return " at " + string(at.JSONPointer)
	}
	return ""
}

// server is whichever server is on the runner's socket.
type server struct {
	start protocol.Start
	http  *http.Client
}

func newServer(start protocol.Start) server {
	return server{start: start, http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", start.Socket)
		},
	}}}
}

func (s server) request(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://hark"+protocol.PathFor(path, s.start.ID), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.start.Secret)
	resp, err := s.http.Do(req)
	if err != nil {
		if _, missing := os.Stat(filepath.Dir(s.start.Socket)); errors.Is(missing, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: its directory is gone", ErrDismissed)
		}
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		err := fmt.Errorf("the server answered %s: %s", resp.Status, bytes.TrimSpace(message))
		if resp.StatusCode == http.StatusUnauthorized {
			err = fmt.Errorf("%w: %w", ErrDismissed, err)
		}
		return nil, err
	}
	return resp, nil
}

func (s server) Orders(ctx context.Context, turn string, obey func(protocol.Order) error) error {
	resp, err := s.request(ctx, http.MethodGet, protocol.OrdersPath+"?"+url.Values{protocol.TurnParameter: {turn}}.Encode(), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	orders := jsontext.NewDecoder(resp.Body)
	for {
		data, err := orders.ReadValue()
		if err != nil {
			return fmt.Errorf("the server is gone: %w", err)
		}
		var order protocol.Order
		if err := protocol.Decode(data, &order); err != nil {
			return err
		}
		if err := obey(order); err != nil {
			return err
		}
	}
}

func (s server) Record(ctx context.Context, record protocol.Record) error {
	data, err := protocol.Encode(record)
	if err != nil {
		return err
	}
	resp, err := s.request(ctx, http.MethodPost, protocol.RecordsPath, data)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var answer protocol.Answer
	if err := json.UnmarshalRead(resp.Body, &answer); err != nil {
		return err
	}
	return answer.Err()
}
