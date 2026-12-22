package events

import "testing"

const (
	hash          = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	contextListed = `{"sessionId":"` + sessionID + `","files":[{"path":"/w/AGENTS.md","sha256":"` + hash + `"}],"skills":[{"name":"review","description":"Review code.","path":"/w/.agents/skills/review/SKILL.md","sha256":"unknown"},{"name":"notes","description":"unknown","path":"/w/.agents/skills/notes/SKILL.md","sha256":"unknown"}]}`
	contextEmpty  = `{"sessionId":"` + sessionID + `","files":[],"skills":[]}`
	contextPast   = `{"sessionId":"` + sessionID + `","files":"unknown","skills":"unknown"}`
	contextAdded  = `{"sessionId":"` + sessionID + `","files":[{"path":"/w/plan.md","sha256":"` + hash + `"}],"skills":"none"}`
)

func TestContextLoadedRoundTrips(t *testing.T) {
	assertRoundTrip[ContextLoaded](t, contextListed, contextEmpty, contextPast, contextAdded)
	assertTags[ContextLoaded](t, contextListed, "session:"+sessionID)
}

func TestContextLoadedRefusesMalformedLists(t *testing.T) {
	assertLoadingRefused[ContextLoaded](t, contextListed,
		`"sha256":"`+hash+`"`, `"sha256":"`+hash[:63]+`"`,
		`"sha256":"`+hash+`"`, `"sha256":"`+hash[:63]+`G"`,
		`"sha256":"`+hash+`"`, `"sha256":""`,
		`"/w/AGENTS.md"`, `"w/AGENTS.md"`,
		`,"sha256":"unknown"`, ``,
		`"description":"Review code.",`, ``,
		`"description":"Review code."`, `"description":" "`,
		`"description":"Review code."`, `"description":"a\nb"`,
		`"files":[`, `"files":[{"path":"/w/AGENTS.md","sha256":"`+hash+`"},`,
		`"files":[`, `"files":null,"x":[`,
	)
	assertLoadingRefused[ContextLoaded](t, contextPast,
		`"files":"unknown"`, `"files":"none"`,
		`"skills":"unknown"`, `"skills":"other"`,
		`"skills":"unknown"`, `"skills":null`,
	)
}

func TestContextLoadedRefusesUnsetLists(t *testing.T) {
	assertEncodingRefused(t, contextListed,
		func(e *ContextLoaded) { e.Files = LoadedFiles{} },
		func(e *ContextLoaded) { e.Skills = SkillCatalog{} },
	)
}

func TestHashOfIsTheHexSHA256(t *testing.T) {
	if got := HashOf([]byte("abc")).String(); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("got %s", got)
	}
}
