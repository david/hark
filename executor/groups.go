package executor

import (
	"errors"
	"syscall"
	"time"
)

func groupAlive(pgid int) bool {
	return !errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH)
}

// LiveGroups drops the process groups that have no process left, so a reused ID is not killed later.
func LiveGroups(pgids []int) []int {
	var live []int
	for _, pgid := range pgids {
		if groupAlive(pgid) {
			live = append(live, pgid)
		}
	}
	return live
}

func KillGroups(pgids []int) {
	pgids = LiveGroups(pgids)
	for _, pgid := range pgids {
		syscall.Kill(-pgid, syscall.SIGTERM)
	}
	deadline := time.Now().Add(killDelay)
	for len(pgids) > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		pgids = LiveGroups(pgids)
	}
	for _, pgid := range pgids {
		syscall.Kill(-pgid, syscall.SIGKILL)
	}
}
