package prompt

import (
	"regexp"
	"strings"
	"testing"
)

func TestTheBasePromptTeachesTheCLIInsideASession(t *testing.T) {
	for _, want := range []string{"Your only tool is\nbash", "`$HARK_SESSION_ID`", "never print\nit", "`hark --help` lists the command groups", "You can't create\n  sessions", "`hark session new` is your child", `hark message send --session "$HARK_PARENT_ID"`, "just end your turn", `{"type":"turn-ended.v1","reason":"completed","errors":[],"durationMs":79279,"tokens":{"in":7797,"out":1633}}`, "`hark session unsubscribe ID` before its first message", "`hark session subscribe ID` sends you", "`hark context add FILE` prints a file and tells you when it changes, so you\ncan reload it: use it only for files whose rules you must keep\nfollowing (instructions, plans, `doc/overview.md`), not for code.", "A command that reaches its time limit, usually 45 minutes, is stopped", "(`CMD > FILE 2>&1 &`)"} {
		if !strings.Contains(Base, want) {
			t.Errorf("the base prompt doesn't say %q", want)
		}
	}
	for _, unwanted := range []string{"`hark skill`", "<!--", "Nothing tells you", "--notify"} {
		if strings.Contains(Base, unwanted) {
			t.Errorf("the base prompt says %q", unwanted)
		}
	}
}

func TestTheBasePromptHoldsNoIDsTimesOrPaths(t *testing.T) {
	for _, pattern := range []string{
		`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`,
		`\d{4}-\d{2}-\d{2}`,
		`\d{2}:\d{2}`,
		`(^|[\s"'(=])(/|~/)[A-Za-z.]`,
	} {
		if match := regexp.MustCompile(pattern).FindString(Base); match != "" {
			t.Errorf("the base prompt holds %q", match)
		}
	}
}
