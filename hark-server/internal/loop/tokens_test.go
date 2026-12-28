package loop

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/harktest"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/processes"
)

func TestARunnerThatCannotStartLeavesTheSessionsOtherTokens(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	m := startOn(t, Config{
		Store: store,
		NewID: harktest.IDs(),
		Now:   time.Now,
		Log:   slog.New(slog.DiscardHandler),
		Launch: func(protocol.Start, func(processes.ProcessID) error) (Process, error) {
			return nil, errors.New("no more processes")
		},
	}, nil)
	m.mu.Lock()
	token := m.tokens.issue(session)
	m.mu.Unlock()

	message(t, store, 1)
	if ended := string(await(t, store, "turn-ended.v1", 1)[0].Data); !strings.Contains(ended, `"errors":["no more processes"]`) {
		t.Errorf("the turn ended with %s", ended)
	}

	if id, ok := m.SessionFor(token); !ok || id != session {
		t.Error("a token of the session's was revoked")
	}
	if len(m.tokens.bySum) != 1 {
		t.Errorf("%d tokens are left, want 1", len(m.tokens.bySum))
	}
}
