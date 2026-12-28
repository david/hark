package runner

import (
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/david/hark/hark-runner/protocol"
)

func openNone(start protocol.Start, _ *slog.Logger) (Runtime, error) {
	return nil, errors.New("no runtime " + start.Runtime)
}

func TestAStartThatIsNoUseIsRefusedInTheFirstTurnWithoutItsSecrets(t *testing.T) {
	const contact = `"id":"i","secret":"hidden-1","socket":"/s"`
	for name, tc := range map[string]struct{ start, want string }{
		"a field of another type":         {`{"protocol":1,` + contact + `,"token":{"hidden-2":"hidden-3"}}`, "the start from the hark server can't be read at /token"},
		"a secret where a number belongs": {`{"protocol":1,` + contact + `,"maxOutput":"hidden-2"}`, "the start from the hark server can't be read at /maxOutput"},
		"a newer version, all different":  {`{"protocol":3,` + contact + `,"token":7,"session":[]}`, "hark speaks runner protocol 2 and the hark server 3: update hark"},
		"no version":                      {`{` + contact + `}`, "hark speaks runner protocol 2 and the hark server an unknown one: update the hark server"},
		"a runtime that it hasn't":        {`{"protocol":1,` + contact + `,"runtime":"other"}`, "no runtime other"},
	} {
		var logged strings.Builder
		start, runtime, err := read([]byte(tc.start), "hark", openNone, slog.New(slog.NewTextHandler(&logged, nil)))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		_, err = runtime.Open(t.Context(), protocol.Session{}, nil)
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: the runtime says %v, want %q", name, err, tc.want)
		}
		if start.ID != "i" || start.Secret != "hidden-1" || start.Socket != "/s" || start.PatienceMs == 0 {
			t.Errorf("%s: it can't reach its server with %+v", name, start)
		}
		if strings.Contains(logged.String(), "hidden") {
			t.Errorf("%s: it logged %s", name, logged.String())
		}
	}
}

func TestARunnerThatNoServerStartedFails(t *testing.T) {
	for _, stdin := range []string{"", "{}", `{"protocol":1,"id":"i","secret":"s"}`, `{"protocol":1`} {
		if _, _, err := read([]byte(stdin), "hark", openNone, slog.New(slog.DiscardHandler)); err == nil || !strings.HasPrefix(err.Error(), "only the hark server starts this") {
			t.Errorf("%q: got %v", stdin, err)
		}
	}
}
