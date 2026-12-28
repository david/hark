package events

import "testing"

const chosenTitle = `{"sessionId":"` + sessionID + `","title":"Review PR 123"}`

func TestATitleDecodesAndEncodesBackUnchanged(t *testing.T) {
	assertRoundTrip[SessionTitled](t, chosenTitle)
	assertTags[SessionTitled](t, chosenTitle, "session:"+sessionID)
}

func TestLoadingRefusesABadTitle(t *testing.T) {
	assertLoadingRefused[SessionTitled](t, chosenTitle,
		`"title":"Review PR 123"`, `"title":""`,
		`"title":"Review PR 123"`, `"title":"  "`,
		`"title":"Review PR 123"`, `"title":"Review\nPR"`,
		`"title":"Review PR 123"`, `"title":null`,
	)
}

func TestAppendingRefusesAZeroTitle(t *testing.T) {
	assertEncodingRefused(t, chosenTitle,
		func(e *SessionTitled) { e.Title = SessionTitle{} },
	)
}

func TestATitleIsOneShortLine(t *testing.T) {
	for _, bad := range []string{"", " ", "a\nb", "a\tb", "a\rb", string(make([]byte, 201))} {
		if _, err := ParseSessionTitle(bad); err == nil {
			t.Errorf("ParseSessionTitle(%q) succeeded", bad)
		}
	}
	if _, err := ParseSessionTitle("Fix the – long ✓ dash"); err != nil {
		t.Error(err)
	}
}
