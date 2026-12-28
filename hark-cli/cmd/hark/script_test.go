package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/david/hark/hark-client/clienttest"
)

var update = flag.Bool("update", false, "update the testscript files, and the recorded requests, from the actual output")

func TestMain(m *testing.M) {
	clienttest.NoRaceExitSleep()
	testscript.Main(m, map[string]func(){"hark": main})
}

// The scripts here test what the commands do by themselves. What they have the server do is tested with it, in
// hark-server/cmd/hark-server.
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
			"server": serverCmd,
			"await":  awaitCmd,
			"sqlq":   sqlqCmd,
			"png":    pngCmd,
		},
	})
}

type serverKey struct{}

func setup(env *testscript.Env) error {
	if err := os.MkdirAll(filepath.Join(env.WorkDir, "home"), 0o700); err != nil {
		return err
	}
	s, err := clienttest.Open(env.WorkDir)
	if err != nil {
		return err
	}
	env.Values[serverKey{}] = s
	env.Defer(func() {
		if err := s.Close(); err != nil {
			env.T().Fatal(err)
		}
	})
	env.Setenv("HARK_SERVER", s.Socket)
	env.Setenv("HARK_BIN", filepath.SplitList(env.Getenv("PATH"))[0])
	return nil
}

func serverCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) == 0 || args[0] != "start" || len(args) > 2 || len(args) == 2 && args[1] != "--listen" {
		ts.Fatalf("usage: server start [--listen]")
	}
	s := ts.Value(serverKey{}).(*clienttest.Server)
	var options clienttest.Options
	if len(args) == 2 {
		if options.Token = ts.Getenv("HARK_SERVER_TOKEN"); options.Token == "" {
			ts.Fatalf("server start --listen needs HARK_SERVER_TOKEN")
		}
	}
	ts.Check(s.Start(options))
	ts.Setenv("HARK_TCP", s.URL)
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
	ts.Check(clienttest.AwaitEvents(ts.Value(serverKey{}).(*clienttest.Server).Socket, args[0], args[1], want))
}

func sqlqCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 1 {
		ts.Fatalf("usage: sqlq QUERY")
	}
	s := ts.Value(serverKey{}).(*clienttest.Server)
	rows, err := s.Query(clienttest.Query{DB: filepath.Join(s.Dir, "hark.db"), SQL: args[0]})
	ts.Check(err)
	for _, fields := range rows {
		fmt.Fprintln(ts.Stdout(), strings.Join(fields, " "))
	}
}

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
