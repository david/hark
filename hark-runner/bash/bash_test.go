package bash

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

func TestACutStreamKeepsWholeCharactersAtBothEndsAndSpillsEverything(t *testing.T) {
	dir := t.TempDir()
	got, err := Exec(Request{Command: "printf 'abcd€-middle-€wxyz'"}, 10, dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	spilled, _ := filepath.Glob(filepath.Join(dir, "stdout-*.txt"))
	if len(spilled) != 1 {
		t.Fatalf("spill files %q", spilled)
	}
	if want := "abcd\n[truncated: 14 B cut of 22 B total, full output at " + spilled[0] + ". Narrow the command or read only the part you need from the file.]\nwxyz"; got.Stdout != want {
		t.Errorf("got %q, want %q", got.Stdout, want)
	}
	if data, err := os.ReadFile(spilled[0]); err != nil || string(data) != "abcd€-middle-€wxyz" {
		t.Errorf("spill file holds %q, %v", data, err)
	}
}

func TestEachStreamHasItsOwnLimit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "spill")
	got, err := Exec(Request{Command: "printf abcd; printf 123456 >&2"}, 4, dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	spilled, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(spilled) != 1 {
		t.Fatalf("spill files %q", spilled)
	}
	want := Response{0, "abcd", "12\n[truncated: 2 B cut of 6 B total, full output at " + spilled[0] + ". Narrow the command or read only the part you need from the file.]\n56"}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestACutStreamThatCannotBeSavedNamesNoFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Exec(Request{Command: "printf 123456"}, 4, file, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := "12\n[truncated: 2 B cut of 6 B total; the full output could not be saved: mkdir " + file + ": not a directory. Narrow the command.]\n56"
	if got.Stdout != want {
		t.Errorf("got %q, want %q", got.Stdout, want)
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

// The runner of a turn from before an update runs the new mw exec, and both read strictly. So neither the request, as
// also the next test has it, nor the response can get another field.
func TestHarkExecReadsAndWritesTheSameJSONForever(t *testing.T) {
	var got strings.Builder
	request := `{"command":"printf \"$A\"; cat >&2; exit 3","description":"d","env":{"A":"a"},"stdin":"i","session":"s"}`
	if err := Serve(strings.NewReader(request), &got, 100, "", 0); err != nil {
		t.Fatal(err)
	}
	if want := `{"exitCode":3,"stdout":"a","stderr":"i"}` + "\n"; got.String() != want {
		t.Errorf("got %s, want %s", got.String(), want)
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
	got, err := Exec(Request{Command: "sleep 600 & echo $!"}, 0, "", 0)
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

func TestAnOrphanThatEndsIsGoneForTheCommandThatWaitsForIt(t *testing.T) {
	got, err := Exec(Request{Command: `pid=$(sleep 0.2 > /dev/null & echo $!); while kill -0 $pid 2> /dev/null; do sleep 0.01; done; echo gone`}, 0, "", 20*time.Second)
	if want := (Response{0, "gone\n", ""}); err != nil || got != want {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestATimeLimitIsWrittenAsItIsSet(t *testing.T) {
	for d, want := range map[time.Duration]string{45 * time.Minute: "45m", 2 * time.Hour: "2h", 90 * time.Minute: "1h30m", 90 * time.Second: "1m30s", 10 * time.Second: "10s", 1500 * time.Millisecond: "1.5s"} {
		if got := formatDuration(d); got != want {
			t.Errorf("%s is written %q, want %q", d, got, want)
		}
	}
}

func TestTheNoticeOfATimeLimitSaysWhetherAnythingStillRuns(t *testing.T) {
	const advice = " Run longer work in the background with its output in a file (CMD > FILE 2>&1 &), and look at it later."
	for stopped, want := range map[bool]string{
		true:  "hark: the command reached its time limit of 45m and was stopped, with everything it started." + advice,
		false: "hark: the command reached its time limit of 45m and was stopped, but some of its processes, such as those run with sudo, could not be stopped and still run." + advice,
	} {
		if got := timeoutNotice(45*time.Minute, stopped); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestServeRunsOneRequestAndPrintsItsResponse(t *testing.T) {
	var out strings.Builder
	if err := Serve(strings.NewReader(`{"command":"cat; echo oops >&2; exit 4","stdin":"in"}`), &out, 0, "", 0); err != nil {
		t.Fatal(err)
	}
	if want := `{"exitCode":4,"stdout":"in","stderr":"oops\n"}` + "\n"; out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
	if err := Serve(strings.NewReader(`{"command":" "}`), &out, 0, "", 0); err == nil || !strings.Contains(err.Error(), "blank") {
		t.Errorf("a blank command: got %v, want an error", err)
	}
}
