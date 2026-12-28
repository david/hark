package loop

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/david/hark/hark-server/internal/core"
)

const (
	firstPause = 250 * time.Millisecond
	longPause  = 30 * time.Second
)

// record saves an event that must not be lost. It tries again at once when another event came between, and with growing
// pauses while the database fails. Once stop ends, it tries one last time. Any other error would only come again, so
// the caller gets it. Each attempt's own context outlives stop.
func (m *Manager) record(stop context.Context, write func(context.Context) error, logged ...any) error {
	pause := firstPause
	for {
		last := stop.Err() != nil
		err := attempt(stop, write)
		if errors.Is(err, core.ErrConflict) {
			continue
		}
		if last || !errors.As(err, &core.StorageError{}) {
			return err
		}
		if stop.Err() == nil {
			m.cfg.Log.Error("the database failed; trying again", append(logged, "pause", pause, "err", err)...)
		}
		wait(stop, pause)
		pause = min(2*pause, longPause)
	}
}

func attempt(stop context.Context, write func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(stop), endTimeout)
	defer cancel()
	return write(ctx)
}

func wait(stop context.Context, pause time.Duration) {
	select {
	case <-stop.Done():
	case <-time.After(pause):
	}
}

// unsaved is the one error of a simpler end, recorded when the real one never can be, whatever its errors held.
func unsaved(what string, err error, earlier ...string) string {
	return strings.ToValidUTF8(strings.Join(append(earlier, what+": "+err.Error()), "\n"), "\uFFFD")
}
