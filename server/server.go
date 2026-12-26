package server

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"
	"uuid"

	"hark/config"
	"hark/core"
	"hark/events"
	"hark/executor"
	"hark/loop"
	"hark/migrations"
	"hark/prompt"
	"hark/runner/process"
	"hark/runner/protocol"
	"hark/runtimes/claudecode"
)

type Runtime struct {
	DefaultModel  events.ModelName
	DefaultEffort events.Effort
	// Settings are what its runners get.
	Settings jsontext.Value
}

// Version says which build of hark the server is.
type Version struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

type Config struct {
	Version       Version
	Socket, DB    string
	Listen        string
	Listener      net.Listener
	ServerToken   string
	DefaultModel  events.ModelName
	DefaultEffort events.Effort
	Claude        claudecode.Config
	// IdleTimeout is how long a session's runner, and its claude, wait for the next turn, 5 minutes when it is 0.
	IdleTimeout time.Duration
	BasePrompt  events.SystemPrompt
	// ConfigFile is the hark.toml the settings come from, for the programs that hark run starts.
	ConfigFile       string
	SystemPromptFile string
	NewID            func() uuid.UUID
	Now              func() time.Time
	Log              *slog.Logger
	HarkPath         string
	Middleware       []protocol.Middleware
	MaxOutput        int64
	Env              []string
	Home             string
	ContextCeiling   string
	ContextFiles     []string
	ContextSkills    []string
	TextFlush        time.Duration
	// HoldLimit is how long a command may hold its session's next turn, 30 seconds when it is 0.
	HoldLimit time.Duration
	// Patience is how long a runner goes on without a server, an hour when it is 0.
	Patience time.Duration
	// RunnerLog gets what the runners log, stderr when it is nil.
	RunnerLog *os.File
}

// ErrRestart, as the cause of the end of Run's context, has the server leave the running turns to the next one.
var ErrRestart = errors.New("the server restarts")

func restarts(stopping context.Context) bool {
	return errors.Is(context.Cause(stopping), ErrRestart)
}

// Run serves until ctx ends. It then ends all turns, unless the server only restarts or can't go on.
func Run(ctx context.Context, cfg Config) error {
	tcp := cfg.Listener
	if tcp != nil {
		defer tcp.Close()
	}
	// The agent's bash runs in the session's cwd, so a relative socket or data directory would point elsewhere there.
	var err error
	if cfg.Socket, err = filepath.Abs(cfg.Socket); err != nil {
		return err
	}
	if cfg.DB, err = filepath.Abs(cfg.DB); err != nil {
		return err
	}
	if (tcp != nil || cfg.Listen != "") && cfg.ServerToken == "" {
		return errors.New("listening on TCP needs a server token")
	}
	listener, err := listen(cfg.Socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	if tcp == nil && cfg.Listen != "" {
		if tcp, err = net.Listen("tcp", cfg.Listen); err != nil {
			return err
		}
		defer tcp.Close()
	}
	if err := os.MkdirAll(filepath.Dir(cfg.DB), 0o700); err != nil {
		return err
	}
	lock, err := lockDB(cfg.DB)
	if err != nil {
		return err
	}
	defer lock.Close()
	// Also when it is to stop already: the runners of the last server are to stop then too, and the database has them.
	db, err := migrations.Open(context.WithoutCancel(ctx), cfg.Log, cfg.DB, cfg.Now)
	if err != nil {
		return err
	}
	defer db.Close()

	store := core.NewEventStore(db, cfg.Now)
	transients := core.NewTransients(cfg.Now)
	windows := core.NewWindows(cfg.Now)
	available, err := cfg.runtimes()
	if err != nil {
		return err
	}
	settings := map[events.RuntimeName]jsontext.Value{}
	for name, runtime := range available {
		settings[name] = runtime.Settings
	}
	maxOutput := cfg.MaxOutput
	if maxOutput == 0 {
		maxOutput = config.DefaultMaxOutput
	}
	dbFile, err := fileID(cfg.DB)
	if err != nil {
		return err
	}
	manager, err := loop.Start(context.WithoutCancel(ctx), loop.Config{
		Store:       store,
		Transients:  transients,
		Runtimes:    settings,
		Launch:      cfg.launch,
		IdleTimeout: cfg.IdleTimeout,
		NewID:       cfg.NewID,
		Now:         cfg.Now,
		Log:         cfg.Log,
		HarkPath:    cfg.HarkPath,
		Socket:      cfg.Socket,
		DataDir:     filepath.Dir(cfg.DB),
		DBFile:      dbFile,
		ConfigFile:  cfg.ConfigFile,
		MaxOutput:   maxOutput,
		Middleware:  cfg.Middleware,
		Env:         cfg.Env,
		TextFlush:   cfg.TextFlush,
		Context:     cfg.contextObserver(),
		HoldLimit:   cfg.HoldLimit,
		Patience:    cfg.Patience,
	})
	if err != nil {
		return err
	}

	if _, _, err := prompt.Render(cfg.SystemPromptFile, cfg.BasePrompt.String(), prompt.Loaded{}, prompt.Data{TopLevel: true, Runtime: "claude-code", Model: cfg.DefaultModel.String(), Effort: cfg.DefaultEffort.String(), Cwd: cfg.Home}); err != nil {
		cfg.Log.Warn("the system prompt template doesn't render; new sessions are refused until it does", "error", err)
	}
	handler := untilStopped(ctx, cfg, routes(cfg, available, store, transients, windows, manager))
	servers := []*http.Server{{Handler: socketRoutes(ctx, handler, cfg, manager)}}
	listeners := []net.Listener{listener}
	logged := []any{"socket", cfg.Socket}
	if tcp != nil {
		servers = append(servers, &http.Server{
			Handler:           requireServerToken(cfg.ServerToken, cfg.Log, handler),
			ReadHeaderTimeout: 10 * time.Second,
		})
		listeners = append(listeners, tcp)
		logged = append(logged, "listen", tcp.Addr().String())
	}
	served := make(chan error, len(servers))
	for i, srv := range servers {
		go func() { served <- srv.Serve(listeners[i]) }()
	}
	cfg.Log.Info("serving", append(logged, "db", cfg.DB)...)

	var failed error
	select {
	case failed = <-served:
	case <-ctx.Done():
	}
	if failed != nil || restarts(ctx) {
		// Clients that dial from now on wait for the next server. Those that just did are still served.
		listener.SetUnlinkOnClose(false)
		os.Remove(cfg.Socket)
		time.Sleep(lastDials)
		var closing sync.WaitGroup
		for _, srv := range servers {
			closing.Go(func() { shutdown(srv, 5*time.Second) })
		}
		closing.Wait()
		manager.Detach()
		if failed == nil {
			cfg.Log.Info("restarting; the running turns go on")
		}
		return failed
	}
	for i, srv := range slices.Backward(servers) {
		if i == 0 {
			// The socket closes last: the runners still have to say how their turns ended.
			manager.Stop()
		}
		if err := shutdown(srv, 2*time.Second); err != nil && failed == nil {
			failed = err
		}
	}
	if failed != nil {
		return failed
	}
	cfg.Log.Info("stopped")
	return nil
}

// lastDials is long enough for a client that dialed the socket before it was removed to be accepted.
const lastDials = 50 * time.Millisecond

// Shutdown waits for connections that never sent a request, such as a client's spare dial.
func shutdown(srv *http.Server, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	err := srv.Shutdown(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		srv.Close()
		return nil
	}
	return err
}

// The in-process notifier only sees this process's appends, so the database must have a single server.
// It's a POSIX lock, not flock: a child forked by this process shares a flock until it execs, which can outlive Close.
func lockDB(db string) (*os.File, error) {
	lock, err := os.OpenFile(db+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	exclusive := syscall.Flock_t{Type: syscall.F_WRLCK, Whence: io.SeekStart}
	if err := syscall.FcntlFlock(lock.Fd(), syscall.F_SETLK, &exclusive); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES) {
			return nil, fmt.Errorf("another hark server is using %s", db)
		}
		return nil, err
	}
	return lock, nil
}

func fileID(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	stat := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), nil
}

func listen(socket string) (*net.UnixListener, error) {
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(socket)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case info.Mode().Type() != fs.ModeSocket:
		return nil, fmt.Errorf("%s exists and is not a socket; not replacing it", socket)
	default:
		if conn, err := net.Dial("unix", socket); err == nil {
			conn.Close()
			return nil, fmt.Errorf("hark already serving on %s", socket)
		}
		if err := os.Remove(socket); err != nil {
			return nil, err
		}
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, err
	}
	listener.SetUnlinkOnClose(true)
	if err := os.Chmod(socket, 0o600); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}

var (
	claudeCode, _    = events.ParseRuntimeName("claude-code")
	scriptedName, _  = events.ParseRuntimeName("scripted")
	scriptedModel, _ = events.ParseModelName("scripted")
)

func (cfg Config) launch(start protocol.Start, started func(executor.ProcessID) error) (loop.Process, error) {
	env, log := cfg.Env, cfg.RunnerLog
	if env == nil {
		env = os.Environ()
	}
	if log == nil {
		log = os.Stderr
	}
	launched, err := process.Launch(start, env, log, started)
	if err != nil {
		return nil, fmt.Errorf("starting the session's process failed: %w", err)
	}
	return launched, nil
}

func (cfg Config) runtimes() (map[events.RuntimeName]Runtime, error) {
	claude := cfg.Claude
	if claude.MaxOutput == 0 {
		claude.MaxOutput = cfg.MaxOutput
	}
	if claude.Path == "" {
		claude.Path = "claude"
	}
	if path, err := exec.LookPath(claude.Path); err == nil {
		claude.Path = path
	} else {
		cfg.Log.Warn("claude was not found; sessions on the claude-code runtime will fail until it is installed", "path", claude.Path)
	}
	settings, err := protocol.Encode(claude)
	if err != nil {
		return nil, err
	}
	return map[events.RuntimeName]Runtime{
		claudeCode:   {DefaultModel: cfg.DefaultModel, DefaultEffort: cfg.DefaultEffort, Settings: settings},
		scriptedName: {DefaultModel: scriptedModel, DefaultEffort: events.DefaultEffort(), Settings: jsontext.Value("{}")},
	}, nil
}
