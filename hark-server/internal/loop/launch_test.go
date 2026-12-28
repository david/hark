package loop

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"
	"testing"

	runner "github.com/david/hark/hark-runner"
	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/processes"
)

// startOn starts a manager whose sessions run on the runtime, in runners inside the test's own process.
func startOn(t *testing.T, cfg Config, runtime runner.Runtime) *Manager {
	t.Helper()
	var m *Manager
	started := make(chan struct{})
	cfg.Runtimes = []events.RuntimeName{storetest.Must(events.ParseRuntimeName("scripted"))}
	if cfg.Launch == nil {
		cfg.Launch = func(start protocol.Start, note func(processes.ProcessID) error) (Process, error) {
			<-started
			if err := note(processes.ProcessID{}); err != nil {
				return nil, err
			}
			ctx, kill := context.WithCancel(context.Background())
			p := &inProcess{kill: kill, gone: make(chan struct{})}
			go func() {
				p.end(runner.Run(ctx, start, runtime, os.Environ(), slog.New(slog.DiscardHandler), direct{m, start}))
			}()
			return p, nil
		}
	}
	var err error
	if m, err = Start(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	close(started)
	t.Cleanup(func() {
		if !m.isLeaving() {
			m.Stop()
		}
	})
	return m
}

type inProcess struct {
	kill context.CancelFunc
	gone chan struct{}
	once sync.Once
	err  error
}

func (p *inProcess) end(err error) {
	p.once.Do(func() {
		p.err = err
		close(p.gone)
	})
}

func (p *inProcess) Wait() error { <-p.gone; return p.err }

// Kill makes it count as gone at once, as a real process is, whatever hangs in it.
func (p *inProcess) Kill() {
	p.end(errors.New("it crashed"))
	p.kill()
}

// direct is the runner's server without HTTP between them.
type direct struct {
	m     *Manager
	start protocol.Start
}

func (d direct) Orders(ctx context.Context, turn string, obey func(protocol.Order) error) error {
	return d.m.Orders(ctx, d.start.ID, d.start.Secret, turn, obey)
}

func (d direct) Record(ctx context.Context, record protocol.Record) error {
	return d.m.Record(ctx, d.start.ID, d.start.Secret, record)
}
