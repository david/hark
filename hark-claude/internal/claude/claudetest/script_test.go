package claudetest_test

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/david/hark/hark-claude/internal/claude/claudetest"
	"github.com/david/hark/hark-client/clienttest"
)

var update = flag.Bool("update", false, "update the testscript files from the actual output")

func TestScript(t *testing.T) {
	// Before any script, as what is missing would be found on PATH.
	clienttest.Bin(t)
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

// testServer is the script's server, once it has needed one, and what its next start is given.
type testServer struct {
	*clienttest.Server
	options clienttest.Options
}

// serverOf's server logs to $WORK/.server.log.
func serverOf(ts *testscript.TestScript) *testServer {
	s := ts.Value(serverKey{}).(*testServer)
	if s.Server == nil {
		var err error
		s.Server, err = clienttest.Open(ts.Getenv("WORK"))
		ts.Check(err)
	}
	return s
}

func setup(env *testscript.Env) error {
	// The server's home, where the commands run that hark run starts from elsewhere.
	if err := os.MkdirAll(filepath.Join(env.WorkDir, "home"), 0o700); err != nil {
		return err
	}
	bin := os.Getenv(clienttest.BinVariable)
	env.Setenv("HARK_SERVER", filepath.Join(env.WorkDir, "hark.sock"))
	env.Setenv("HARK_BIN", bin)
	env.Setenv("PATH", clienttest.Path(bin))
	env.Setenv("GORACE", "atexit_sleep_ms=0")
	env.Setenv("XDG_RUNTIME_DIR", "")
	env.Setenv("XDG_STATE_HOME", "")
	env.Setenv("FAKE_CLAUDE_DIR", filepath.Join(env.WorkDir, ".fake-claude"))
	env.Setenv("XDG_CONFIG_HOME", filepath.Join(env.WorkDir, ".config"))
	s := &testServer{}
	env.Values[serverKey{}] = s
	env.Defer(func() {
		if s.Server != nil {
			if err := s.Close(); err != nil {
				env.T().Fatal(err)
			}
		}
	})
	return nil
}

func serverCmd(ts *testscript.TestScript, neg bool, args []string) {
	const usage = "usage: server start|stop|restart|effort LEVEL"
	if neg || len(args) == 0 || (len(args) == 2) != (args[0] == "effort") {
		ts.Fatalf(usage)
	}
	s := serverOf(ts)
	switch args[0] {
	case "start":
		s.start(ts)
	case "stop":
		ts.Check(s.Stop())
	case "restart":
		ts.Check(s.Stop())
		s.start(ts)
	case "effort":
		s.options.Effort = args[1]
	default:
		ts.Fatalf(usage)
	}
}

func (s *testServer) start(ts *testscript.TestScript) {
	s.options.Env = agentEnv(ts)
	ts.Check(s.Start(s.options))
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
	db := dbFile(ts, &args)
	_, err := serverOf(ts).Query(clienttest.Query{DB: db, SQL: args[0], Exec: true})
	ts.Check(err)
}

// oldDBCmd makes hark.db the one that testdata/NAME.sql holds, in which $WORK stands for the script's directory.
func oldDBCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 1 {
		ts.Fatalf("usage: old-db NAME")
	}
	dump, err := os.ReadFile(filepath.Join(testdata, args[0]+".sql"))
	ts.Check(err)
	sqlCmd(ts, false, []string{strings.ReplaceAll(string(dump), "$WORK", ts.Getenv("WORK"))})
}

func claudeScriptCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) == 0 {
		ts.Fatalf("usage: claude-script NAME...")
	}
	var script []byte
	for _, name := range args {
		data, err := claudetest.Fixture(name)
		ts.Check(err)
		script = append(script, data...)
	}
	dir := ts.Getenv("FAKE_CLAUDE_DIR")
	ts.Check(os.MkdirAll(dir, 0o700))
	ts.Check(os.WriteFile(filepath.Join(dir, "script.jsonl"), script, 0o600))
}

var testdata, _ = filepath.Abs("testdata")

func pngCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 3 || len(args) > 4 || len(args) == 4 && args[2] != "noise" {
		ts.Fatalf("usage: png W H [noise] FILE")
	}
	w, err := strconv.Atoi(args[0])
	ts.Check(err)
	h, err := strconv.Atoi(args[1])
	ts.Check(err)
	ts.Check(os.WriteFile(ts.MkAbs(args[len(args)-1]), clienttest.PNG(w, h, len(args) == 4), 0o600))
}

func sqlqCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 1 || len(args) > 2 {
		ts.Fatalf("usage: sqlq [DBFILE] QUERY")
	}
	db := dbFile(ts, &args)
	rows, err := serverOf(ts).Query(clienttest.Query{DB: db, SQL: args[0]})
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
	ts.Check(clienttest.AwaitEvents(filepath.Join(ts.Getenv("WORK"), "hark.sock"), args[0], args[1], want))
}

// agentEnv gives the agent's commands the script's own variables, which the server's process doesn't have.
func agentEnv(ts *testscript.TestScript) []string {
	var env []string
	for _, name := range []string{"WORK", "HOME", "PATH", "TMPDIR", "HARK_SERVER_TOKEN", "CLAUDE_CODE_EFFORT_LEVEL", "FAKE_CLAUDE_DIR"} {
		env = append(env, name+"="+ts.Getenv(name))
	}
	// hark-claude-compact finds the sessions where the server's claude has them.
	return append(env, "CLAUDE_CONFIG_DIR="+filepath.Join(ts.Getenv("FAKE_CLAUDE_DIR"), "claude-config"))
}
