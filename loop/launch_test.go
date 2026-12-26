package loop

import (
	"context"
	"encoding/json/jsontext"
	"log/slog"
	"os"
	"testing"

	"hark/events"
	"hark/harktest/storetest"
	"hark/runner"
	"hark/runtimes"
)

// startOn starts a manager whose sessions run on the runtime, in runners inside the test's own process.
func startOn(t *testing.T, cfg Config, runtime runtimes.Runtime) *Manager {
	t.Helper()
	var m *Manager
	started := make(chan struct{})
	cfg.Runtimes = map[events.RuntimeName]jsontext.Value{storetest.Must(events.ParseRuntimeName("scripted")): jsontext.Value("{}")}
	if cfg.Launch == nil {
		cfg.Launch = func(start runner.Start) (Process, error) {
			<-started
			ctx, kill := context.WithCancel(context.Background())
			p := &inProcess{kill: kill, gone: make(chan struct{})}
			go func() {
				defer close(p.gone)
				p.err = runner.Run(ctx, start, runtime, os.Environ(), slog.New(slog.DiscardHandler), direct{m, start})
			}()
			return p, nil
		}
	}
	m = Start(t.Context(), cfg)
	close(started)
	t.Cleanup(m.Stop)
	return m
}

type inProcess struct {
	kill context.CancelFunc
	gone chan struct{}
	err  error
}

func (p *inProcess) Wait() error { <-p.gone; return p.err }
func (p *inProcess) Kill()       { p.kill() }

// direct is the runner's server without HTTP between them.
type direct struct {
	m     *Manager
	start runner.Start
}

func (d direct) Orders(ctx context.Context, obey func(runner.Order) error) error {
	return d.m.Orders(ctx, d.start.ID, d.start.Secret, obey)
}

func (d direct) Record(ctx context.Context, record runner.Record) error {
	return d.m.Record(ctx, d.start.ID, d.start.Secret, record)
}
