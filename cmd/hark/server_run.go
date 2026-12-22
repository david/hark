package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	"uuid"

	"hark/client"
	"hark/config"
	"hark/events"
	"hark/prompt"
	"hark/runtimes/claudecode"
	"hark/server"
	"hark/settings"
)

var serverRunCommand = command{
	name:    "server run",
	args:    "[--socket PATH] [--listen ADDR] [--db PATH] [--model M] [--effort LEVEL] [--config FILE]",
	summary: `Run the server until SIGINT or SIGTERM. The user starts it, usually as a systemd service; agents don't.`,
	about: `Run the hark server on a Unix socket until SIGINT or SIGTERM. Logs go to stderr. Sessions run on the claude-code runtime. --model and --effort are the defaults a new session gets when it names none; the session records them and keeps them if the server restarts with others.

Settings live in hark.toml, read at start: restart the server to apply a change. Its [server] table takes these keys, all optional. A flag overrides its key, even with an empty value (--listen= serves on the socket only).
  [server]
  listen = "100.x.y.z:7070"   # as --listen
  model = "opus"              # as --model
  effort = "default"          # as --effort
  socket = "/abs/hark.sock"   # as --socket; HARK_SERVER in the server's environment overrides it, and clients need it in their HARK_SERVER
  db = "/abs/hark.db"         # as --db
  extra-path = ["/abs/bin"]   # directories added at the end of PATH, for claude, middleware and the sessions' bash
An unknown key or table stops the server, but the keys of [compactor] and [titler] are left to those programs. doc/examples/hark.toml in hark's repository has every table, with the defaults.

With --listen or listen it also serves plain HTTP on TCP, for clients on other machines: every request there must carry the server token, and its caller is the user. hark has no TLS, so listen on a private network's address, such as Tailscale's. The socket stays, without the token, and sessions use it. The token is never in hark.toml. It comes from HARK_SERVER_TOKEN, else from the systemd credential hark-server-token (the file of that name in $CREDENTIALS_DIRECTORY). Without one, the server refuses to start. Neither variable reaches claude or the sessions' bash. By hand: HARK_SERVER_TOKEN="$(secret-tool lookup service hark)" hark server run --listen 100.x.y.z:7070. As a service: doc/examples/hark.service in hark's repository, which needs no edits.`,
	run: serverRun,
}

func serverRun(fs *flag.FlagSet, args []string, _ io.Writer) error {
	socket := fs.String("socket", "", "the socket to listen on (default $HARK_SERVER, else $XDG_RUNTIME_DIR/hark.sock)")
	db := fs.String("db", "", "the SQLite database (default $XDG_STATE_HOME/hark/hark.db, else ~/.local/state/hark/hark.db)")
	model := fs.String("model", "opus", "the claude-code runtime's default model")
	effort := fs.String("effort", "default", "the default thinking effort of new sessions: "+events.EffortLevels()+"; default means the model's own")
	listen := fs.String("listen", "", "also serve on this TCP address, host:port, with the server token (default: the socket only)")
	configFile := fs.String("config", "", "the hark.toml to read (default $XDG_CONFIG_HOME/hark/hark.toml, else ~/.config/hark/hark.toml; a missing default means the defaults). The system-prompt.md next to it is the system prompt template")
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
	if err := os.Unsetenv(settings.CredentialsDirectory); err != nil {
		return err
	}
	if err := settings.ExtendPath(loaded.Server.ExtraPath); err != nil {
		return err
	}
	if *socket == "" {
		if *socket, err = client.ServerAddress(os.Getenv); err != nil {
			return err
		}
		if client.IsURL(*socket) {
			return errors.New("hark server run needs a socket; pass --socket")
		}
	}
	if *db == "" {
		if *db, err = defaultDB(); err != nil {
			return err
		}
	}
	configPath := *configFile
	if configPath == "" {
		if configPath, err = settings.DefaultPath(os.Getenv); err != nil {
			return err
		}
	}
	systemPromptFile, err := filepath.Abs(filepath.Join(filepath.Dir(configPath), config.SystemPromptName))
	if err != nil {
		return err
	}
	hark, err := os.Executable()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return server.Run(ctx, server.Config{
		Version:          buildVersion(),
		Socket:           *socket,
		Listen:           *listen,
		ServerToken:      serverToken,
		DB:               *db,
		DefaultModel:     defaultModel,
		DefaultEffort:    defaultEffort,
		Claude:           claudeConfig(loaded.Claude),
		BasePrompt:       basePrompt(),
		SystemPromptFile: systemPromptFile,
		NewID:            uuid.NewV7,
		Now:              time.Now,
		Log:              slog.New(slog.NewTextHandler(os.Stderr, nil)),
		HarkPath:         hark,
		Middleware:       loaded.Middleware,
		MaxOutput:        loaded.MaxOutput,
		Home:             home,
		ContextFiles:     loaded.ContextFiles,
		ContextSkills:    loaded.ContextSkills,
		TextFlush:        loaded.TextFlush,
	})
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
	token, err := settings.Token(os.Getenv)
	if err != nil || token != "" {
		return token, err
	}
	return "", fmt.Errorf(`listening on %s needs a server token, and there is none. Do one of these:
- for the systemd service, with systemd 258 or later, encrypt a token of yours, then restart the service:
    YOUR-COMMAND-THAT-PRINTS-THE-TOKEN | systemd-creds encrypt --user --name=%s - ~/.config/hark/server-token.cred
- by hand, set HARK_SERVER_TOKEN
- to serve on the socket only, remove listen from hark.toml's [server] table, or --listen`, listen, settings.TokenCredential)
}

func basePrompt() events.SystemPrompt {
	base, _ := events.ParseSystemPrompt(prompt.Base + "\n\n" + systemPromptCommands())
	return base
}

func claudeConfig(c config.Claude) claudecode.Config {
	return claudecode.Config{Path: c.Path, Env: c.Env, IdleTimeout: c.IdleTimeout, ConfigDir: c.ConfigDir}
}

func loadConfig(path string) (config.Config, error) {
	if path != "" {
		return config.Load(path, true)
	}
	path, err := settings.DefaultPath(os.Getenv)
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
