package events

import (
	"strings"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
)

func assertRoundTrip[E core.Event](t *testing.T, samples ...string) {
	t.Helper()
	for _, sample := range samples {
		loaded, err := core.Decode[E]([]byte(sample))
		if err != nil {
			t.Fatalf("decoding %s: %v", sample, err)
		}
		encoded, err := core.Encode(loaded)
		if err != nil {
			t.Fatal(err)
		}
		if string(encoded) != sample {
			t.Errorf("got %s, want %s", encoded, sample)
		}
	}
}

func assertTags[E core.Event](t *testing.T, sample string, want ...string) {
	t.Helper()
	event, err := core.Decode[E]([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tag := range event.Tags() {
		got = append(got, tag.String())
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("got %v, want %v", got, want)
	}
}

func assertLoadingRefused[E core.Event](t *testing.T, sample string, replacements ...string) {
	t.Helper()
	for i := 0; i+1 < len(replacements); i += 2 {
		if !strings.Contains(sample, replacements[i]) {
			t.Fatalf("%s does not contain %s", sample, replacements[i])
		}
		data := strings.Replace(sample, replacements[i], replacements[i+1], 1)
		if _, err := core.Decode[E]([]byte(data)); err == nil {
			t.Errorf("loading %s succeeded, want an error", data)
		}
	}
}

func assertEncodingRefused[E core.Event](t *testing.T, sample string, clears ...func(*E)) {
	t.Helper()
	for _, clear := range clears {
		event, err := core.Decode[E]([]byte(sample))
		if err != nil {
			t.Fatal(err)
		}
		clear(&event)
		if _, err := core.Encode(event); err == nil {
			t.Errorf("encoding %+v succeeded, want an error", event)
		}
	}
}
