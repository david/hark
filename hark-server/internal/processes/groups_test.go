package processes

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

func findGroup(id ProcessID) *Group { return FindGroups([]ProcessID{id})[0] }

func TestAGroupIsKilledAfterItsLeaderHasExited(t *testing.T) {
	for name, find := range map[string]func(*Group) *Group{
		"by the server that opened it": func(g *Group) *Group { return g },
		"by the next server":           func(g *Group) *Group { return findGroup(g.ID) },
	} {
		t.Run(name, func(t *testing.T) {
			cmd, opened := startGroup(t, "sleep 600 & exit 0")
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			group := find(opened)
			if group == nil || !group.Alive() {
				t.Fatal("the group counts as gone while its sleep runs")
			}
			KillGroups([]*Group{group})
			if group.Alive() || findGroup(opened.ID) != nil {
				t.Error("the group is still there")
			}
		})
	}
}

// As the ID of something that is gone can't be made to come again here, what is gone is given the ID of a live one.
func TestWhatHasTheIDOfAGroupThatIsGoneIsNotSignalled(t *testing.T) {
	cmd, gone := startGroup(t, "exit 0")
	cmd.Wait()
	live, theirs := startGroup(t, "exec sleep 600")
	orphaned, left := startGroup(t, "sleep 600 & exit 0")
	orphaned.Wait()

	reused := func(id ProcessID, change func(*ProcessID)) ProcessID { change(&id); return id }
	for name, id := range map[string]ProcessID{
		"another start":                    reused(theirs.ID, func(id *ProcessID) { id.Started-- }),
		"another boot":                     reused(theirs.ID, func(id *ProcessID) { id.Boot = "other" }),
		"no leader, and another session":   reused(left.ID, func(id *ProcessID) { id.Session = live.Process.Pid }),
		"no leader, and an earlier start":  reused(left.ID, func(id *ProcessID) { id.Started += 1000 }),
		"no leader, and another boot":      reused(left.ID, func(id *ProcessID) { id.Boot = "other" }),
		"the session's ID is a new leader": reused(left.ID, func(id *ProcessID) { id.PID, id.Started = live.Process.Pid, theirs.ID.Started-1 }),
	} {
		t.Run(name, func(t *testing.T) {
			if findGroup(id) != nil || id.Alive() {
				t.Error("it was taken for the group that is gone")
			}
			id.Kill()
			for _, leader := range []*Group{{ID: id, leader: gone.leader}, {ID: id}} {
				KillGroups([]*Group{leader})
			}
			if !theirs.Alive() || !left.Alive() {
				t.Error("another group was signalled")
			}
		})
	}
	KillGroups([]*Group{theirs, left})
	live.Wait()
}

func TestAProcessIsFoundAgainAndWaitedForWithoutBeingItsParent(t *testing.T) {
	cmd, group := startGroup(t, "exec sleep 600")
	if !group.ID.Alive() {
		t.Fatal("it counts as gone")
	}
	go group.ID.Kill()
	group.ID.Wait()
	cmd.Wait()
	if group.ID.Alive() {
		t.Error("it is still there")
	}
}

func TestAGroupWithoutItsLeaderCountsAsThereAsLongAsAnyOfIt(t *testing.T) {
	cmd, opened := startGroup(t, "sleep 600 & sleep 600 & exit 0")
	cmd.Wait()
	group := findGroup(opened.ID)
	for left := 2; left > 0; left-- {
		if !group.Alive() {
			t.Fatalf("it counts as gone while %d of its processes run", left)
		}
		group.member.Load().Kill()
		group.member.Load().Wait()
	}
	if group.Alive() {
		t.Error("it is still there")
	}
}
