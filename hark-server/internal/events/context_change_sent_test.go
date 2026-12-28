package events

import "testing"

const (
	fileChangeSent    = `{"sessionId":"` + sessionID + `","messageId":"` + messageID + `","path":"/w/AGENTS.md","content":"text"}`
	fileChangeNotText = `{"sessionId":"` + sessionID + `","messageId":"` + messageID + `","path":"/w/data.bin","content":"not-text"}`
	catalogChangeSent = `{"sessionId":"` + sessionID + `","messageId":"` + messageID + `","added":["deploy"],"changed":[],"removed":["old","older"]}`
)

func TestFileChangeSentRoundTrips(t *testing.T) {
	assertRoundTrip[FileChangeSent](t, fileChangeSent, fileChangeNotText)
	assertTags[FileChangeSent](t, fileChangeSent, "session:"+sessionID, "message:"+messageID)
}

func TestFileChangeSentRefusesBadValues(t *testing.T) {
	assertLoadingRefused[FileChangeSent](t, fileChangeSent,
		`"content":"text"`, `"content":"binary"`,
		`"content":"text"`, `"content":""`,
		`,"content":"text"`, ``,
		`"/w/AGENTS.md"`, `"AGENTS.md"`,
	)
	assertEncodingRefused(t, fileChangeSent,
		func(e *FileChangeSent) { e.Content = FileContent{} },
		func(e *FileChangeSent) { e.MessageID = MessageID{} },
	)
}

func TestCatalogChangeSentRoundTrips(t *testing.T) {
	assertRoundTrip[CatalogChangeSent](t, catalogChangeSent)
	assertTags[CatalogChangeSent](t, catalogChangeSent, "session:"+sessionID, "message:"+messageID)
}

func TestCatalogChangeSentRefusesBadLists(t *testing.T) {
	assertLoadingRefused[CatalogChangeSent](t, catalogChangeSent,
		`"changed":[]`, `"changed":null`,
		`"changed":[]`, `"changed":"none"`,
		`"added":["deploy"]`, `"added":[""]`,
		`"removed":["old","older"]`, `"removed":["old","old"]`,
		`,"removed":["old","older"]`, ``,
	)
	assertEncodingRefused(t, catalogChangeSent,
		func(e *CatalogChangeSent) { e.Changed = SkillNames{} },
		func(e *CatalogChangeSent) { e.Added = SkillNames{} },
	)
}
