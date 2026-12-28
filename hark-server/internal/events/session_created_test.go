package events

import (
	"testing"
)

const (
	sessionID = "00000000-0000-7000-8000-000000000002"
	parentID  = "00000000-0000-7000-8000-000000000001"
	topLevel  = `{"sessionId":"` + sessionID + `","runtime":"scripted","model":"scripted","effort":"default","cwd":"/w","systemPrompt":"Use hark.\n","spawnedBy":"none","forkedFrom":"none"}`
	spawned   = `{"sessionId":"` + sessionID + `","runtime":"scripted","model":"scripted","effort":"default","cwd":"/w","systemPrompt":"Use hark.\n","spawnedBy":"` + parentID + `","forkedFrom":{"sessionId":"` + parentID + `","position":7}}`
)

func TestFixedJSONDecodesAndEncodesBackUnchanged(t *testing.T) {
	assertRoundTrip[SessionCreated](t, topLevel, spawned)
}

func TestATopLevelSessionIsTaggedOnlyWithItsID(t *testing.T) {
	assertTags[SessionCreated](t, topLevel, "session:"+sessionID)
}

func TestASpawnedForkIsAlsoTaggedWithItsRoles(t *testing.T) {
	assertTags[SessionCreated](t, spawned, "session:"+sessionID, "spawnedBy:"+parentID, "forkedFrom:"+parentID)
}

func TestLoadingRefusesAMissingKey(t *testing.T) {
	assertLoadingRefused[SessionCreated](t, topLevel, `,"forkedFrom":"none"`, "")
}

func TestLoadingRefusesANullKey(t *testing.T) {
	assertLoadingRefused[SessionCreated](t, topLevel,
		`"spawnedBy":"none"`, `"spawnedBy":null`,
		`"forkedFrom":"none"`, `"forkedFrom":null`,
	)
}

func TestLoadingRefusesAnUnknownKey(t *testing.T) {
	assertLoadingRefused[SessionCreated](t, topLevel, `}`, `,"title":"x"}`)
	assertLoadingRefused[SessionCreated](t, spawned, `"position":7`, `"position":7,"x":1`)
}

func TestLoadingRefusesAMalformedProperty(t *testing.T) {
	assertLoadingRefused[SessionCreated](t, topLevel,
		`"cwd":"/w"`, `"cwd":"w"`,
		`"forkedFrom":"none"`, `"forkedFrom":"nothing"`,
	)
	assertLoadingRefused[SessionCreated](t, spawned, `"position":7`, `"position":0`)
}

func TestAppendingRefusesAZeroProperty(t *testing.T) {
	assertEncodingRefused(t, topLevel,
		func(e *SessionCreated) { e.Model = ModelName{} },
		func(e *SessionCreated) { e.Effort = Effort{} },
		func(e *SessionCreated) { e.SpawnedBy = Spawner{} },
		func(e *SessionCreated) { e.ForkedFrom = ForkPoint{} },
	)
}

func TestLoadingRefusesAnUnknownEffort(t *testing.T) {
	assertLoadingRefused[SessionCreated](t, topLevel, `"effort":"default"`, `"effort":"turbo"`)
}
