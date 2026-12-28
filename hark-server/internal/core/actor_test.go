package core

import "testing"

func TestMetadataParsesBackItsActorAndClient(t *testing.T) {
	for raw, want := range map[string]string{
		`{"actor":"user","client":"claude-code"}`:                                  "user claude-code",
		`{"actor":"system","client":"none"}`:                                       "system none",
		`{"actor":"session:00000000-0000-7000-8000-000000000001","client":"none"}`: "session:00000000-0000-7000-8000-000000000001 none",
	} {
		actor, client, err := ParseMetadata([]byte(raw))
		label, _ := client.MarshalText()
		if err != nil || actor.String()+" "+string(label) != want {
			t.Errorf("ParseMetadata(%s) = %v %s, %v", raw, actor, label, err)
		}
	}
	for _, raw := range []string{`{"actor":"root","client":"none"}`, `{"actor":"session:x","client":"none"}`, `{"actor":"user","client":"Bad"}`, `{"actor":"user"}`} {
		if _, _, err := ParseMetadata([]byte(raw)); err == nil {
			t.Errorf("ParseMetadata(%s) succeeded", raw)
		}
	}
}
