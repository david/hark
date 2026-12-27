package main

import (
	"bytes"
	"database/sql"
	"flag"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"hark/claude/claudetest"
	"hark/claude/compact"
	"hark/client"
	"hark/client/clienttest"
	"hark/events"
	"hark/harktest/servertest"
	"hark/runner/protocol"
)

var update = flag.Bool("update", false, "update the testscript files from the actual output")

func TestMain(m *testing.M) {
	clienttest.NoRaceExitSleep()
	testscript.Main(m, map[string]func(){"hark": main, "hark-claude": harkClaude, "claude": claudetest.Main, "hark-claude-compact": compact.Main})
}

// harkClaude takes the server's version of the protocol from the file $WORK/server-protocol, if there is one, as if it
// were of another version than the server.
func harkClaude() {
	if version, err := os.ReadFile(filepath.Join(os.Getenv("WORK"), "server-protocol")); err == nil && slices.Equal(os.Args[1:], []string{protocol.Command}) {
		start, err := io.ReadAll(os.Stdin)
		if err != nil {
			panic(err)
		}
		r, w, err := os.Pipe()
		if err != nil {
			panic(err)
		}
		os.Stdin = r
		go func() {
			w.Write(bytes.Replace(start, []byte(fmt.Sprintf(`"protocol":%d`, protocol.Version)), []byte(`"protocol":`+strings.TrimSpace(string(version))), 1))
			w.Close()
		}()
	}
	claudetest.HarkClaude()
}

func TestScript(t *testing.T) {
	testscript.Run(t, testscript.Params{
		Dir:                 "testdata/script",
		RequireExplicitExec: true,
		RequireUniqueNames:  true,
		UpdateScripts:       *update,
		Setup:               setup,
		Cmds: map[string]func(*testscript.TestScript, bool, []string){
			"server":        serverCmd,
			"ready":         readyCmd,
			"sql":           sqlCmd,
			"old-db":        oldDBCmd,
			"await":         awaitCmd,
			"claude-script": claudeScriptCmd,
			"sqlq":          sqlqCmd,
			"png":           pngCmd,
		},
	})
}

type serverKey struct{}

// testServer is the script's server, once it has started one, and what its next start is given.
type testServer struct {
	*servertest.Instance
	log     *os.File
	listen  bool
	options clienttest.Options
}

// setup's server logs to $WORK/.server.log.
func setup(env *testscript.Env) error {
	socket := filepath.Join(env.WorkDir, "hark.sock")
	if len(socket) > 100 {
		return fmt.Errorf("socket path %s is over 100 bytes; set TMPDIR to a shorter directory", socket)
	}
	// The server's home, where the commands run that hark run starts from elsewhere.
	if err := os.MkdirAll(filepath.Join(env.WorkDir, "home"), 0o700); err != nil {
		return err
	}
	env.Setenv("HARK_SERVER", socket)
	env.Setenv("HARK_BIN", filepath.SplitList(env.Getenv("PATH"))[0])
	env.Setenv("XDG_RUNTIME_DIR", "")
	env.Setenv("XDG_STATE_HOME", "")
	env.Setenv("FAKE_CLAUDE_DIR", filepath.Join(env.WorkDir, ".fake-claude"))
	env.Setenv("XDG_CONFIG_HOME", filepath.Join(env.WorkDir, ".config"))
	s := &testServer{}
	env.Values[serverKey{}] = s
	env.Defer(func() {
		if s.Running() {
			s.Stop()
		}
		s.log.Close()
	})
	return nil
}

func serverCmd(ts *testscript.TestScript, neg bool, args []string) {
	const usage = "usage: server start [--listen]|stop|restart|effort LEVEL|hold-limit DURATION"
	if len(args) == 2 && args[0] == "effort" && !neg {
		effort, err := events.ParseEffort(args[1])
		ts.Check(err)
		ts.Value(serverKey{}).(*testServer).options.Effort = effort.String()
		return
	}
	if len(args) == 2 && args[0] == "hold-limit" && !neg {
		limit, err := time.ParseDuration(args[1])
		ts.Check(err)
		ts.Value(serverKey{}).(*testServer).options.HoldLimit = limit
		return
	}
	if neg || len(args) == 0 || len(args) > 2 || len(args) == 2 && (args[0] != "start" || args[1] != "--listen") {
		ts.Fatalf(usage)
	}
	s := ts.Value(serverKey{}).(*testServer)
	switch args[0] {
	case "start":
		s.listen = len(args) == 2
		s.start(ts)
	case "stop":
		ts.Check(s.Stop())
	case "restart":
		ts.Check(s.Stop())
		s.start(ts)
	default:
		ts.Fatalf(usage)
	}
}

func (s *testServer) start(ts *testscript.TestScript) {
	if s.Instance == nil {
		var err error
		s.log, err = os.OpenFile(filepath.Join(ts.Getenv("WORK"), ".server.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		ts.Check(err)
		s.Instance = servertest.NewInstance(ts.Getenv("WORK"), s.log)
	}
	s.options.Env, s.options.Token = agentEnv(ts), ""
	if s.listen {
		if s.options.Token = ts.Getenv("HARK_SERVER_TOKEN"); s.options.Token == "" {
			ts.Fatalf("server start --listen needs HARK_SERVER_TOKEN")
		}
	}
	cfg, err := s.Start(s.options)
	ts.Check(err)
	if s.listen {
		ts.Setenv("HARK_TCP", "http://"+cfg.Listener.Addr().String())
	}
}

func readyCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 1 {
		ts.Fatalf("usage: ready SOCKET")
	}
	ts.Check(clienttest.WaitReady(ts.MkAbs(args[0]), nil))
}

func dbFile(ts *testscript.TestScript, args *[]string) string {
	if len(*args) == 2 {
		file := ts.MkAbs((*args)[0])
		*args = (*args)[1:]
		return file
	}
	return filepath.Join(ts.Getenv("WORK"), "hark.db")
}

func sqlCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 1 || len(args) > 2 {
		ts.Fatalf("usage: sql [DBFILE] STATEMENT")
	}
	db, err := sql.Open("sqlite", dbFile(ts, &args))
	ts.Check(err)
	defer db.Close()
	_, err = db.Exec(args[0])
	ts.Check(err)
}

// oldDBCmd makes hark.db the one that testdata/NAME.sql holds, in which $WORK stands for the script's directory.
func oldDBCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 1 {
		ts.Fatalf("usage: old-db NAME")
	}
	dump, err := os.ReadFile(filepath.Join(filepath.Dir(fixtures), args[0]+".sql"))
	ts.Check(err)
	sqlCmd(ts, false, []string{strings.ReplaceAll(string(dump), "$WORK", ts.Getenv("WORK"))})
}

func claudeScriptCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) == 0 {
		ts.Fatalf("usage: claude-script NAME...")
	}
	var script []byte
	for _, name := range args {
		data, err := os.ReadFile(filepath.Join(fixtures, name+".jsonl"))
		ts.Check(err)
		script = append(script, data...)
	}
	dir := ts.Getenv("FAKE_CLAUDE_DIR")
	ts.Check(os.MkdirAll(dir, 0o700))
	ts.Check(os.WriteFile(filepath.Join(dir, "script.jsonl"), script, 0o600))
}

var fixtures, _ = filepath.Abs("testdata/claude")

// pngCmd writes a W×H PNG: one colour, or noise, which compresses so badly that it stays big.
func pngCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 3 || len(args) > 4 || len(args) == 4 && args[2] != "noise" {
		ts.Fatalf("usage: png W H [noise] FILE")
	}
	w, err := strconv.Atoi(args[0])
	ts.Check(err)
	h, err := strconv.Atoi(args[1])
	ts.Check(err)
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2))
	for i := range img.Pix {
		switch {
		case i%4 == 3:
			img.Pix[i] = 255
		case len(args) == 4:
			img.Pix[i] = uint8(r.Uint32())
		default:
			img.Pix[i] = 128
		}
	}
	f, err := os.Create(ts.MkAbs(args[len(args)-1]))
	ts.Check(err)
	defer f.Close()
	ts.Check(png.Encode(f, img))
}

func sqlqCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 1 || len(args) > 2 {
		ts.Fatalf("usage: sqlq [DBFILE] QUERY")
	}
	db, err := sql.Open("sqlite", dbFile(ts, &args))
	ts.Check(err)
	defer db.Close()
	rows, err := servertest.Rows(db, args[0])
	ts.Check(err)
	for _, fields := range rows {
		fmt.Fprintln(ts.Stdout(), strings.Join(fields, " "))
	}
}

func awaitCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 2 || len(args) > 3 {
		ts.Fatalf("usage: await SESSION TYPE [N]")
	}
	want := 1
	if len(args) == 3 {
		n, err := strconv.Atoi(args[2])
		ts.Check(err)
		want = n
	}
	http := client.HTTP(filepath.Join(ts.Getenv("WORK"), "hark.sock"))
	deadline := time.Now().Add(awaitTimeout)
	got := 0
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://hark/sessions/" + args[0] + "/events?type=" + args[1])
		ts.Check(err)
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		ts.Check(err)
		got = 0
		for line := range strings.Lines(string(body)) {
			if strings.HasPrefix(line, "id: ") {
				got++
			}
		}
		if got >= want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	ts.Fatalf("session %s has %d %s events after %s, want %d", args[0], got, args[1], awaitTimeout, want)
}

// Generous, because a stress run under -race slows everything down; a passing step returns at once.
const awaitTimeout = 30 * time.Second

// agentEnv gives the agent's commands the script's own variables, which the in-process server doesn't have.
func agentEnv(ts *testscript.TestScript) []string {
	var env []string
	for _, name := range []string{"WORK", "HOME", "PATH", "TMPDIR", "HARK_SERVER_TOKEN", "CLAUDE_CODE_EFFORT_LEVEL", "FAKE_CLAUDE_DIR"} {
		env = append(env, name+"="+ts.Getenv(name))
	}
	// hark-claude-compact finds the sessions where the server's claude has them.
	return append(env, "CLAUDE_CONFIG_DIR="+filepath.Join(ts.Getenv("FAKE_CLAUDE_DIR"), "claude-config"))
}
