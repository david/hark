package process

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"hark/client"
	"hark/runner"
	"hark/runner/protocol"
	"hark/runtimes"
	"hark/runtimes/claudecode"
	"hark/runtimes/scripted"
)

// Main runs the runner whose Start is on stdin, until its server stops it or is gone for too long.
func Main(stdin io.Reader, stderr io.Writer) error {
	name()
	// The one that reads its log may go away with the server, and that must not end the runner.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	data, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	var start protocol.Start
	if err := protocol.Decode(data, &start); err != nil {
		return fmt.Errorf("hark starts runners itself; this one's start could not be read: %w", err)
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	runtime, err := open(start.Runtime, start.Settings, log)
	if err != nil {
		return err
	}
	return runner.Run(context.Background(), start, runtime, os.Environ(), log, server{start: start, http: client.HTTP(start.Socket)})
}

func open(name string, settings jsontext.Value, log *slog.Logger) (runtimes.Runtime, error) {
	switch name {
	case "claude-code":
		var cfg claudecode.Config
		if err := protocol.Decode(settings, &cfg); err != nil {
			return nil, fmt.Errorf("the claude-code runtime's settings: %w", err)
		}
		cfg.Log = log
		return claudecode.New(cfg), nil
	case "scripted":
		return scripted.Runtime{}, nil
	}
	return nil, errors.New("hark has no runtime " + name)
}

// server is whichever server is on the runner's socket.
type server struct {
	start protocol.Start
	http  *http.Client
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
			return nil, fmt.Errorf("%w: its directory is gone", runner.ErrDismissed)
		}
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		err := fmt.Errorf("the server answered %s: %s", resp.Status, bytes.TrimSpace(message))
		if resp.StatusCode == http.StatusUnauthorized {
			err = fmt.Errorf("%w: %w", runner.ErrDismissed, err)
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
