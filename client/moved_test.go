package client

import "testing"

func TestSettingsInATableAreFoundWhateverElseIsInTheFile(t *testing.T) {
	for content, want := range map[string]bool{
		"": false,
		"[claude]\n# path = 'x'\n\n[server]\nmodel = 'x'\n":  false,
		"[claude]\npath = 'x'\n":                             true,
		"[server]\nmodel = 'x\n[claude]\r\n  path = 'x'\r\n": true,
		"[claude.env]\nA = 'x'\n":                            true,
		"\ufeff[claude]\npath = 'x'\n":                       true,
		"[claude.env]\n":                                     false,
		" [ 'claude' . env ] # why\nA = 'x'\n":               true,
		"[\"claude\"]\npath = 'x'\n":                         true,
		"claude.path = 'x'\n":                                true,
		"claude = { path = 'x' }\n":                          true,
		"[server]\nclaude = 'x'\n":                           false,
		"[claudette]\npath = 'x'\n":                          false,
		"[server]\nextra-path = [\n  '/a',\n]\n[claude]\n":   false,
	} {
		if got := HasTable([]byte(content), "claude"); got != want {
			t.Errorf("%q: got %t", content, got)
		}
	}
}
