package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
	"github.com/david/hark/hark-client/clienttest"
)

func TestMain(m *testing.M) {
	clienttest.NoRaceExitSleep()
	testscript.Main(m, map[string]func(){"hark-worktree": main})
}

func TestScript(t *testing.T) {
	// Before any script, as what is missing would be found on PATH.
	bin := clienttest.Bin(t)
	testscript.Run(t, testscript.Params{
		Dir:                 "testdata/script",
		RequireExplicitExec: true,
		RequireUniqueNames:  true,
		Setup: func(env *testscript.Env) error {
			env.Setenv("HARK_SESSION_ID", "")
			env.Setenv("GIT_CONFIG_GLOBAL", env.WorkDir+"/gitconfig")
			env.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
			env.Setenv("PATH", bin+string(filepath.ListSeparator)+env.Getenv("PATH"))
			env.Setenv("HARK_SERVER", filepath.Join(env.WorkDir, "hark.sock"))
			identity := "[user]\n\tname = t\n\temail = t@t\n"
			if err := os.WriteFile(env.WorkDir+"/gitconfig", []byte(identity), 0o600); err != nil {
				return err
			}
			return os.Mkdir(filepath.Join(env.WorkDir, "home"), 0o700)
		},
		Cmds: map[string]func(*testscript.TestScript, bool, []string){
			"sessions": sessionsCmd,
			"await":    awaitCmd,
		},
	})
}

func startServer(ts *testscript.TestScript) {
	s, err := clienttest.Open(ts.Getenv("WORK"))
	ts.Check(err)
	ts.Defer(func() { ts.Check(s.Close()) })
	var env []string
	for _, name := range []string{"WORK", "HOME", "PATH", "TMPDIR", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM"} {
		env = append(env, name+"="+ts.Getenv(name))
	}
	ts.Check(s.Start(clienttest.Options{Env: env}))
}

// sessionsCmd starts a session in the current directory and has it spawn the others, and sets a variable to the ID of
// each. The turns in FILE come after the one that spawns.
func sessionsCmd(ts *testscript.TestScript, neg bool, args []string) {
	next := "reply ok\n"
	if len(args) > 2 && args[0] == "--script" {
		next, args = ts.ReadFile(args[1]), args[2:]
	}
	if neg || len(args) == 0 {
		ts.Fatalf("usage: sessions [--script FILE] NAME [CHILD...]")
	}
	if _, err := os.Stat(ts.Getenv("HARK_SERVER")); err != nil {
		startServer(ts)
	}
	c, err := client.New(ts.Getenv("HARK_SERVER"), "", "", "")
	ts.Check(err)
	script := next
	if len(args) > 1 {
		ts.Check(os.WriteFile(ts.Getenv("WORK")+"/child.txt", []byte(next), 0o600))
		script = `bash {"command":"for i in ` + strings.Join(args[1:], " ") + `; do hark session new --runtime scripted --script $WORK/child.txt; done","description":"Spawn"}` +
			"\nreply ok\n---\n" + next
	}
	id, err := c.NewSession(context.Background(), api.NewSession{Runtime: "scripted", Script: script, Cwd: ts.MkAbs(".")})
	ts.Check(err)
	ts.Setenv(args[0], id)
	if len(args) == 1 {
		return
	}
	_, err = c.Send(context.Background(), id, "go")
	ts.Check(err)
	ts.Check(clienttest.AwaitEvents(ts.Getenv("HARK_SERVER"), id, "turn-ended", 1))
	list, err := c.Sessions(context.Background())
	ts.Check(err)
	children := args[1:]
	for _, s := range list {
		if s.SpawnedBy == id && len(children) > 0 {
			ts.Setenv(children[0], s.SessionID)
			children = children[1:]
		}
	}
	if len(children) > 0 {
		ts.Fatalf("no session for %v", children)
	}
}

func awaitCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 2 || len(args) > 3 {
		ts.Fatalf("usage: await SESSION TYPE [N]")
	}
	n := 1
	if len(args) == 3 {
		var err error
		n, err = strconv.Atoi(args[2])
		ts.Check(err)
	}
	ts.Check(clienttest.AwaitEvents(ts.Getenv("HARK_SERVER"), args[0], args[1], n))
}

func TestTheTreeHasEveryDescendant(t *testing.T) {
	var got []string
	for _, s := range treeOf([]api.ListedSession{
		{SessionID: "top", SpawnedBy: "none"}, {SessionID: "a", SpawnedBy: "top"}, {SessionID: "other", SpawnedBy: "none"},
		{SessionID: "deep", SpawnedBy: "a"}, {SessionID: "theirs", SpawnedBy: "other"}, {SessionID: "b", SpawnedBy: "top"},
	}, "top") {
		got = append(got, s.SessionID)
	}
	if want := []string{"top", "a", "b", "deep"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
