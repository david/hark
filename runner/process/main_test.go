package process

import (
	"log/slog"
	"strings"
	"testing"

	"hark/runner/protocol"
)

func TestAStartThatIsNoUseIsRefusedInTheFirstTurnWithoutItsSecrets(t *testing.T) {
	const contact = `"id":"i","secret":"hidden-1","socket":"/s"`
	for name, tc := range map[string]struct{ start, want string }{
		"a field of another type":         {`{"protocol":1,` + contact + `,"token":{"hidden-2":"hidden-3"}}`, "the start from the hark server can't be read at /token"},
		"a secret where a number belongs": {`{"protocol":1,` + contact + `,"maxOutput":"hidden-2"}`, "the start from the hark server can't be read at /maxOutput"},
		"a newer version, all different":  {`{"protocol":2,` + contact + `,"token":7,"session":[]}`, "hark runner speaks runner protocol 1 and the hark server 2: update hark runner"},
		"no version":                      {`{` + contact + `}`, "hark runner speaks runner protocol 1 and the hark server an unknown one: update the hark server"},
		"a runtime that hark hasn't":      {`{"protocol":1,` + contact + `,"runtime":"other"}`, "hark has no runtime other"},
		"settings that can't be read":     {`{"protocol":1,` + contact + `,"runtime":"claude-code","settings":{"env":"hidden-2"}}`, "the claude-code runtime's settings can't be read at /env"},
	} {
		var logged strings.Builder
		start, runtime, err := read([]byte(tc.start), slog.New(slog.NewTextHandler(&logged, nil)))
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
		if _, _, err := read([]byte(stdin), slog.New(slog.DiscardHandler)); err == nil || !strings.HasPrefix(err.Error(), "only the hark server starts this") {
			t.Errorf("%q: got %v", stdin, err)
		}
	}
}
