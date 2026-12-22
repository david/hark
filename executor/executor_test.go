package executor

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSizesParseInBinaryUnits(t *testing.T) {
	for raw, want := range map[string]int64{"1": 1, "10B": 10, "4KiB": 4096, "1MiB": 1 << 20, "2GiB": 2 << 30} {
		if got, err := ParseSize(raw); err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "0", "1MB", "1.5MiB", "-1", "99999999999GiB"} {
		if _, err := ParseSize(raw); err == nil {
			t.Errorf("ParseSize(%q) succeeded, want an error", raw)
		}
	}
}

func TestSizesFormatWithAtMostOneDecimal(t *testing.T) {
	for n, want := range map[int64]string{5: "5 B", 1024: "1 KiB", 1536: "1.5 KiB", 48 << 20: "48 MiB", 1<<20 + 1: "1 MiB", 3 << 30: "3 GiB"} {
		if got := FormatSize(n); got != want {
			t.Errorf("FormatSize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestACutStreamKeepsWholeCharactersAndSpillsEverything(t *testing.T) {
	dir := t.TempDir()
	c := &capture{name: "stdout", limit: 5, dir: dir}
	for _, chunk := range []string{"ab", "cd€", "xyz"} {
		c.Write([]byte(chunk))
	}
	c.close()

	text := c.text()
	path := c.spill.Name()
	if want := "abcd\n[truncated: 10 B total, full output at " + path + "]"; text != want {
		t.Errorf("got %q, want %q", text, want)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "abcd€xyz" {
		t.Errorf("spill file holds %q, %v", data, err)
	}
	if filepath.Dir(path) != dir || !strings.HasPrefix(filepath.Base(path), "stdout-") {
		t.Errorf("spill file at %s", path)
	}
}

func TestAStreamAtTheLimitIsUnchanged(t *testing.T) {
	c := &capture{name: "stdout", limit: 4, dir: t.TempDir()}
	c.Write([]byte("ab"))
	c.Write([]byte("cd"))
	if got := c.text(); got != "abcd" || c.spill != nil {
		t.Errorf("got %q, spill %v", got, c.spill)
	}
}

func TestExecArgvPassesTheLimitAndSpillDirToHarkExec(t *testing.T) {
	got := ExecArgv("/bin/hark", 4096, "/data/spill")
	if want := []string{"/bin/hark", "mw", "exec", "--max-output", "4096", "--spill-dir", "/data/spill"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAChainsResponseIsDecodedStrictly(t *testing.T) {
	for script, want := range map[string]Response{
		`echo '{"exitCode":2,"stdout":"o","stderr":"e"}'`:         {2, "o", "e"},
		`echo '{"exitCode":2,"stdout":"o"}'`:                      failed(errorString(`invalid response: want {"exitCode","stdout","stderr"}`), nil),
		`echo '{"exitCode":300,"stdout":"","stderr":""}'`:         failed(errorString("invalid response: exit code 300 is not in 0-255"), nil),
		`echo broken >&2; exit 3`:                                 failed(errorString("exit status 3"), []byte("broken\n")),
		`echo '{"exitCode":0,"stdout":"","stderr":"","extra":1}'`: {},
		`head -c 2000000 /dev/zero | tr '\0' a`:                   failed(errorString("the response is over 1 MiB"), nil),
	} {
		got := chain(script).Run(t.Context(), Request{Command: "x"})
		if want == (Response{}) {
			if got.ExitCode != 126 || !strings.Contains(got.Stderr, `unknown object member name "extra"`) {
				t.Errorf("%s: got %+v", script, got)
			}
			continue
		}
		if got != want {
			t.Errorf("%s: got %+v, want %+v", script, got, want)
		}
	}
}

func TestAChainGetsTheRequestOnStdin(t *testing.T) {
	file := filepath.Join(t.TempDir(), "request.json")
	chain(`cat > `+file+`; echo '{"exitCode":0,"stdout":"","stderr":""}'`).Run(t.Context(), Request{Command: "c", Description: "d", Env: map[string]string{"A": "a"}, Stdin: "i", Session: "s"})
	got, err := os.ReadFile(file)
	if want := `{"command":"c","description":"d","env":{"A":"a"},"stdin":"i","session":"s"}` + "\n"; err != nil || string(got) != want {
		t.Errorf("got %s, %v; want %s", got, err, want)
	}
}

func TestCancellingAChainKillsItsWholeProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan Response)
	go func() {
		done <- chain(`trap '' TERM; sleep 100 & echo $! > `+pidFile+`; wait`).Run(ctx, Request{Command: "x"})
	}()
	var pid int
	for pid == 0 {
		data, _ := os.ReadFile(pidFile)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		time.Sleep(5 * time.Millisecond)
	}

	cancel()

	if got := <-done; got != (Response{130, "", "hark: interrupted"}) {
		t.Errorf("got %+v", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for running(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("the chain's child %d is still running", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func running(pid int) bool {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	return len(fields) > 0 && fields[0] != "Z"
}

type errorString string

func (e errorString) Error() string { return string(e) }

func chain(script string) Chain {
	return Chain{Argv: []string{"sh", "-c", script}, Env: os.Environ(), MaxOutput: 1}
}

func TestABackgroundProcessDoesNotHoldTheCallAndKeepsRunning(t *testing.T) {
	start := time.Now()
	got, err := Exec(Request{Command: "sleep 600 & echo $!"}, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(got.Stdout))
	if err != nil {
		t.Fatalf("got %+v", got)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("the call took %s", elapsed)
	}
	if !running(pid) {
		t.Error("the background process is gone")
	}
}

func TestServeRunsOneRequestAndPrintsItsResponse(t *testing.T) {
	var out strings.Builder
	if err := Serve(strings.NewReader(`{"command":"cat; echo oops >&2; exit 4","stdin":"in"}`), &out, 0, ""); err != nil {
		t.Fatal(err)
	}
	if want := `{"exitCode":4,"stdout":"in","stderr":"oops\n"}` + "\n"; out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
	if err := Serve(strings.NewReader(`{"command":" "}`), &out, 0, ""); err == nil || !strings.Contains(err.Error(), "blank") {
		t.Errorf("a blank command: got %v, want an error", err)
	}
}
