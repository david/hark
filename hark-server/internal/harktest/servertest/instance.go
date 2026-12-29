package servertest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/david/hark/hark-client/clienttest"
	"github.com/david/hark/hark-server/internal/config"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest"
	"github.com/david/hark/hark-server/internal/server"
)

// Instance is a server in a directory, with the settings files there. Its IDs and its clock go on when it is started
// again.
type Instance struct {
	dir     string
	log     *os.File
	newID   func() uuid.UUID
	ticking func() time.Time
	still   stillClock
	stop    context.CancelFunc
	stopped chan struct{}
	err     error
}

type stillClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *stillClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func NewInstance(dir string, log *os.File) *Instance {
	return &Instance{dir: dir, log: log, newID: harktest.IDs(), ticking: harktest.Clock(), still: stillClock{now: harktest.Start}}
}

func (s *Instance) Advance(d time.Duration) {
	s.still.mu.Lock()
	defer s.still.mu.Unlock()
	s.still.now = s.still.now.Add(d)
}

// Start returns the server's settings once it answers.
func (s *Instance) Start(o clienttest.Options) (server.Config, error) {
	if s.Running() {
		return server.Config{}, errors.New("server already running")
	}
	cfg := Config(s.dir, s.newID, s.ticking)
	switch o.Clock {
	case "":
	case clienttest.RealClock:
		cfg.Now = time.Now
	case clienttest.StillClock:
		cfg.Now = s.still.Now
	default:
		return cfg, fmt.Errorf("there is no clock %q", o.Clock)
	}
	if o.RandomIDs {
		cfg.NewID = uuid.NewV7
	}
	cfg.Env = merged(os.Environ(), o.Env)
	cfg.HoldLimit = o.HoldLimit
	cfg.Log = slog.New(slog.NewTextHandler(s.log, nil))
	cfg.RunnerLog = s.log
	runtime := cfg.Runtimes[cfg.DefaultRuntime]
	var err error
	if o.Effort != "" {
		if runtime.DefaultEffort, err = events.ParseEffort(o.Effort); err != nil {
			return cfg, err
		}
	}
	if o.Model != "" {
		if runtime.DefaultModel, err = events.ParseModelName(o.Model); err != nil {
			return cfg, err
		}
	}
	cfg.Runtimes[cfg.DefaultRuntime] = runtime
	settings, err := config.Load(filepath.Join(s.dir, "hark.toml"), false)
	if err != nil {
		return cfg, err
	}
	cfg.Middleware, cfg.MaxOutput, cfg.BashTimeout = settings.Middleware, settings.MaxOutput, settings.BashTimeout
	cfg.ContextFiles, cfg.ContextSkills = settings.ContextFiles, settings.ContextSkills
	cfg.TextFlush = settings.TextFlush
	if settings.Found {
		cfg.ConfigFile = filepath.Join(s.dir, "hark.toml")
	}
	cfg.ConfigDir = s.dir
	cfg.SystemPromptFile = filepath.Join(s.dir, config.SystemPromptName)
	cfg.IdleTimeout = settings.Server.IdleTimeout
	if o.Token != "" {
		cfg.ServerToken = o.Token
		if cfg.Listener, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return cfg, err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	s.stop, s.stopped = cancel, stopped
	go func() {
		s.err = server.Run(ctx, cfg)
		close(stopped)
	}()
	if err := clienttest.WaitReady(cfg.Socket, stopped); err != nil {
		return cfg, errors.Join(err, s.Stop())
	}
	return cfg, nil
}

// merged has each name once, as the last of two that are alike counts to some programs and the first to others.
func merged(env, added []string) []string {
	name := func(entry string) string { n, _, _ := strings.Cut(entry, "="); return n }
	return append(slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		return slices.ContainsFunc(added, func(a string) bool { return name(a) == name(entry) })
	}), added...)
}

// Running is false also for an Instance that was never made.
func (s *Instance) Running() bool {
	return s != nil && s.stopped != nil
}

// Stop returns the error that the server ended with.
func (s *Instance) Stop() error {
	if !s.Running() {
		return errors.New("server not running")
	}
	s.stop()
	<-s.stopped
	s.stopped = nil
	return s.err
}

// Rows are those of a query, each value as text.
func Rows(db *sql.DB, query string, args ...any) ([][]string, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var all [][]string
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		var fields []string
		for _, value := range values {
			switch v := value.(type) {
			case nil:
				fields = append(fields, "NULL")
			case []byte:
				fields = append(fields, string(v))
			default:
				fields = append(fields, fmt.Sprint(v))
			}
		}
		all = append(all, fields)
	}
	return all, rows.Err()
}
