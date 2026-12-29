package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	"uuid"

	"github.com/david/hark/hark-server/internal/config"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/processes"
	"github.com/david/hark/hark-server/internal/prompt"
	"github.com/david/hark/hark-server/internal/server"
)

var runCommand = command{
	name:    "run",
	args:    "[--socket PATH] [--listen ADDR] [--db PATH] [--model M] [--effort LEVEL] [--config FILE]",
	summary: `Run the server until SIGINT, SIGTERM, SIGHUP or SIGUSR1; the last leaves the running turns to the next server. The user starts it, usually as a systemd service; agents don't.`,
	about: `Run the hark server on a Unix socket until SIGINT, SIGTERM, SIGHUP or SIGUSR1. Logs go to stderr.

SIGINT, SIGTERM and SIGHUP, which closing its terminal sends, end every running turn, and all that the sessions' commands left running; as a systemd service, also what detached itself from them, with setsid. Under nohup, SIGHUP does nothing. SIGUSR1 is for a restart: the turns go on, each in a process of its own, hark-claude, and the next server on the same socket and database carries on with them. So they do when the server is killed or crashes. A runner that finds no server for an hour ends its turn and leaves. Compactions and other commands started by hark run end with a server that stops or restarts, but when it is killed or crashes, a program that such a command started may go on, as a service until the next stop. systemctl --user restart sends SIGUSR1, with hark-server/examples/hark.service in hark's repository.

Sessions run on the claude-code runtime, which is in the program hark-claude: the server looks for it next to hark-server, never on PATH. --model and --effort are the defaults a new session gets when it names none; the session records them and keeps them if the server restarts with others.

Settings live in hark.toml, read at start: restart the server to apply a change. How Claude Code runs is in claude.toml, in the same directory, which hark-claude --help describes. The [server] table of hark.toml takes these keys, all optional. A flag overrides its key, even with an empty value (--listen= serves on the socket only).
  [server]
  listen = "100.x.y.z:7070"   # as --listen
  model = "opus"              # as --model
  effort = "default"          # as --effort
  socket = "/abs/hark.sock"   # as --socket; HARK_SERVER in the server's environment overrides it, and clients need it in their HARK_SERVER
  db = "/abs/hark.db"         # as --db
  extra-path = ["/abs/bin"]   # directories added at the end of PATH, for claude, middleware and the sessions' bash
  idle-timeout = "5m"         # how long an idle session's claude keeps running
An unknown key or table stops the server. hark-server/examples/hark.toml in hark's repository has every setting, with the defaults.

With --listen or listen it also serves plain HTTP on TCP, for clients on other machines: every request there must carry the server token, and its caller is the user. hark has no TLS, so listen on a private network's address, such as Tailscale's. The socket stays, without the token, and sessions use it. The token is never in hark.toml. It comes from HARK_SERVER_TOKEN, else from the systemd credential hark-server-token (the file of that name in $CREDENTIALS_DIRECTORY). Without one, the server refuses to start. Neither variable reaches claude or the sessions' bash. By hand: HARK_SERVER_TOKEN="$(secret-tool lookup service hark)" hark-server run --listen 100.x.y.z:7070. As a service: hark-server/examples/hark.service in hark's repository, which needs no edits.`,
	run: runServer,
}

const systemdExecPID = "SYSTEMD_EXEC_PID"

var (
	claudeCode, _    = events.ParseRuntimeName("claude-code")
	scriptedName, _  = events.ParseRuntimeName("scripted")
	scriptedModel, _ = events.ParseModelName("scripted")
)

func runServer(fs *flag.FlagSet, args []string, _ io.Writer) error {
	// Before anything else, as a signal that comes earlier is lost, or ends the server and leaves its runners.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGUSR1)
	// Notify would undo nohup.
	if !signal.Ignored(syscall.SIGHUP) {
		signal.Notify(signals, syscall.SIGHUP)
	}
	socket := fs.String("socket", "", "the socket to listen on (default $HARK_SERVER, else $XDG_RUNTIME_DIR/hark.sock)")
	db := fs.String("db", "", "the SQLite database (default $XDG_STATE_HOME/hark/hark.db, else ~/.local/state/hark/hark.db)")
	model := fs.String("model", "opus", "the claude-code runtime's default model")
	effort := fs.String("effort", "default", "the default thinking effort of new sessions: "+events.EffortLevels()+"; default means the model's own")
	listen := fs.String("listen", "", "also serve on this TCP address, host:port, with the server token (default: the socket only)")
	configFile := fs.String("config", "", "the hark.toml to read (default $XDG_CONFIG_HOME/hark/hark.toml, else ~/.config/hark/hark.toml; a missing default means the defaults). The system-prompt.md next to it is the system prompt template, and claude.toml has the settings for Claude Code")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	loaded, err := loadConfig(*configFile)
	if err != nil {
		return err
	}
	if err := applyServerSettings(fs, loaded.Server); err != nil {
		return err
	}
	defaultModel, err := events.ParseModelName(*model)
	if err != nil {
		return usageError{err}
	}
	defaultEffort, err := events.ParseEffort(*effort)
	if err != nil {
		return usageError{err}
	}
	var serverToken string
	if *listen != "" {
		if serverToken, err = listenToken(*listen); err != nil {
			return err
		}
	}
	// Claude and the sessions' bash inherit this environment, and the credentials path must not reach them.
	if err := os.Unsetenv(config.CredentialsDirectory); err != nil {
		return err
	}
	// With it, a server that an agent starts could take this one's service for its own.
	service := processes.ServiceCgroup(os.Getenv(systemdExecPID))
	if err := os.Unsetenv(systemdExecPID); err != nil {
		return err
	}
	if err := config.ExtendPath(loaded.Server.ExtraPath); err != nil {
		return err
	}
	if *socket == "" {
		if *socket, err = config.Socket(os.Getenv); err != nil {
			return err
		}
	}
	if *db == "" {
		if *db, err = defaultDB(); err != nil {
			return err
		}
	}
	configPath := *configFile
	if configPath == "" {
		if configPath, err = config.DefaultPath(os.Getenv); err != nil {
			return err
		}
	}
	if configPath, err = filepath.Abs(configPath); err != nil {
		return err
	}
	settingsRead := configPath
	if !loaded.Found {
		settingsRead = ""
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	hark, err := os.Executable()
	if err != nil {
		return err
	}
	warnWithoutHark(log, filepath.Dir(hark))
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	ctx, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	go func() {
		if <-signals == syscall.SIGUSR1 {
			stop(server.ErrRestart)
		}
		stop(nil)
	}()
	err = server.Run(ctx, server.Config{
		Version:        buildVersion(),
		Socket:         *socket,
		Listen:         *listen,
		ServerToken:    serverToken,
		DB:             *db,
		DefaultRuntime: claudeCode,
		Runtimes: map[events.RuntimeName]server.Runtime{
			claudeCode:   {Program: "hark-claude", DefaultModel: defaultModel, DefaultEffort: defaultEffort},
			scriptedName: {DefaultModel: scriptedModel, DefaultEffort: events.DefaultEffort()},
		},
		IdleTimeout:      loaded.Server.IdleTimeout,
		BasePrompt:       basePrompt(),
		ConfigFile:       settingsRead,
		ConfigDir:        filepath.Dir(configPath),
		SystemPromptFile: filepath.Join(filepath.Dir(configPath), config.SystemPromptName),
		NewID:            uuid.NewV7,
		Now:              time.Now,
		Log:              log,
		HarkPath:         hark,
		Middleware:       loaded.Middleware,
		MaxOutput:        loaded.MaxOutput,
		BashTimeout:      loaded.BashTimeout,
		Home:             home,
		ContextFiles:     loaded.ContextFiles,
		ContextSkills:    loaded.ContextSkills,
		TextFlush:        loaded.TextFlush,
	})
	// What the sessions' commands detached, with setsid, is known to nobody but the service.
	if service != "" && ctx.Err() != nil && !errors.Is(context.Cause(ctx), server.ErrRestart) {
		processes.EndCgroup(service)
	}
	return err
}

// warnWithoutHark looks where the sessions' commands do: next to the server first, then on its PATH.
func warnWithoutHark(log *slog.Logger, dir string) {
	if _, err := exec.LookPath(filepath.Join(dir, "hark")); err == nil {
		return
	}
	if _, err := exec.LookPath("hark"); err != nil {
		log.Warn("the sessions won't find the program hark, so their hark commands will fail: install it next to hark-server", "dir", dir)
	}
}

func applyServerSettings(fs *flag.FlagSet, s config.Server) error {
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	socket := s.Socket
	if os.Getenv("HARK_SERVER") != "" {
		socket = ""
	}
	for name, value := range map[string]string{"listen": s.Listen, "model": s.Model, "effort": s.Effort, "socket": socket, "db": s.DB} {
		if value == "" || given[name] {
			continue
		}
		if err := fs.Set(name, value); err != nil {
			return err
		}
	}
	return nil
}

func listenToken(listen string) (string, error) {
	token, err := config.Token(os.Getenv)
	if err != nil || token != "" {
		return token, err
	}
	return "", fmt.Errorf(`listening on %s needs a server token, and there is none. Do one of these:
- for the systemd service, with systemd 258 or later, encrypt a token of yours, then restart the service:
    YOUR-COMMAND-THAT-PRINTS-THE-TOKEN | systemd-creds encrypt --user --name=%s - ~/.config/hark/server-token.cred
- by hand, set HARK_SERVER_TOKEN
- to serve on the socket only, remove listen from hark.toml's [server] table, or --listen`, listen, config.TokenCredential)
}

func basePrompt() events.SystemPrompt {
	base, _ := events.ParseSystemPrompt(prompt.Base + "\n\n" + prompt.Commands)
	return base
}

func loadConfig(path string) (config.Config, error) {
	if path != "" {
		return config.Load(path, true)
	}
	path, err := config.DefaultPath(os.Getenv)
	if err != nil {
		return config.Config{}, err
	}
	return config.Load(path, false)
}

func defaultDB() (string, error) {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "hark", "hark.db"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state", "hark", "hark.db"), nil
}
