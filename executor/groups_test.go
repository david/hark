package executor

import (
	"os/exec"
	"syscall"
	"testing"
)

func startGroup(t *testing.T, script string) (*exec.Cmd, *Group) {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	group, err := OpenGroup(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	return cmd, group
}

func TestAGroupIsKilledAfterItsLeaderHasExited(t *testing.T) {
	cmd, group := startGroup(t, "sleep 600 & exit 0")
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if len(LiveGroups([]*Group{group})) != 1 {
		t.Fatal("the group counts as gone while its sleep runs")
	}
	KillGroups([]*Group{group})
	if len(LiveGroups([]*Group{group})) != 0 {
		t.Error("the group is still there")
	}
}

// As the ID of a group that is gone can't be made to come again here, the gone group is given the ID of a live one.
func TestAGroupWhoseIDIsSomethingElsesIsNotSignalled(t *testing.T) {
	cmd, gone := startGroup(t, "exit 0")
	cmd.Wait()
	other, theirs := startGroup(t, "exec sleep 600")
	gone.id = other.Process.Pid
	KillGroups([]*Group{gone})
	if len(LiveGroups([]*Group{theirs})) != 1 || len(LiveGroups([]*Group{gone})) != 0 {
		t.Error("the other group was signalled or taken for the one that is gone")
	}
	KillGroups([]*Group{theirs})
	other.Wait()
}
