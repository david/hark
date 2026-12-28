package processes

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func TestOnlyAServicesMainProcessHasItsCgroup(t *testing.T) {
	const service = "/user.slice/user-1000.slice/user@1000.service/app.slice/hark.service"
	for _, c := range []struct{ name, execPID, group, want string }{
		{"the main process", "42", service, service},
		{"started by another service's main process", "41", service, ""},
		{"no service", "", service, ""},
		{"a terminal", "42", "/user.slice/user-1000.slice/user@1000.service/app.slice/app-terminal.scope", ""},
		{"a login", "42", "/user.slice/user-1000.slice/session-2.scope", ""},
		{"a slice", "42", "/user.slice", ""},
		{"a cgroup within the service's", "42", service + "/part", ""},
		{"a container's root", "42", "/", ""},
		{"no cgroups", "42", "", ""},
	} {
		if got := serviceCgroup(c.execPID, 42, c.group); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestEndCgroup(t *testing.T) {
	// Always one made here: the tests themselves may run in the cgroup of a hark server.
	group := filepath.Join(cgroupOf(os.Getpid()), "harktest-"+strconv.Itoa(os.Getpid()))
	nested := filepath.Join(group, "nested")
	for _, g := range []string{group, nested} {
		dir := filepath.Join(cgroupRoot, g)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Skip("can't make a cgroup here: ", err)
		}
		defer os.Remove(dir)
	}
	start := func(group, script string) *exec.Cmd {
		t.Helper()
		dir, err := os.Open(filepath.Join(cgroupRoot, group))
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		cmd := exec.Command("bash", "-c", script)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, UseCgroupFD: true, CgroupFD: int(dir.Fd())}
		if err := cmd.Start(); err != nil {
			t.Skip("can't start a process in a cgroup here: ", err)
		}
		go cmd.Wait()
		return cmd
	}
	outside := exec.Command("sleep", "60")
	if err := outside.Start(); err != nil {
		t.Fatal(err)
	}
	defer outside.Wait()
	defer outside.Process.Kill()

	polite := filepath.Join(t.TempDir(), "polite")
	start(group, "trap 'echo asked > "+polite+"; exit' TERM; while true; do sleep 0.01; done")
	start(group, "trap '' TERM; while true; do sleep 0.01; done")
	start(nested, "trap '' TERM; hop() { sleep 0.01; hop & exit; }; hop")
	time.Sleep(200 * time.Millisecond)
	if n := len(cgroupProcesses(group)); n < 3 {
		t.Fatalf("%d processes in the cgroup, want at least 3", n)
	}

	EndCgroup(group)
	time.Sleep(100 * time.Millisecond)
	if left := cgroupProcesses(group); len(left) > 0 {
		t.Errorf("still running: %v", left)
	}
	if data, _ := os.ReadFile(polite); string(data) != "asked\n" {
		t.Error("a process that ends on SIGTERM got no time to")
	}
	if err := outside.Process.Signal(syscall.Signal(0)); err != nil {
		t.Error("a process outside the cgroup was ended")
	}
}
