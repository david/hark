package send_context_changes

import (
	"fmt"
	"strings"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

var theSession = storetest.Must(events.ParseSessionID(sessionID))

func path(raw string) events.FilePath {
	return storetest.Must(events.ParseFilePath(raw))
}

func loaded(files []events.LoadedFile, skills events.SkillCatalog) events.ContextLoaded {
	return events.ContextLoaded{SessionID: theSession, Files: storetest.Must(events.NewLoadedFiles(files)), Skills: skills}
}

func file(p, text string) events.LoadedFile {
	return events.LoadedFile{Path: path(p), SHA256: events.HashOf([]byte(text))}
}

func skill(name, description, text string) events.CatalogedSkill {
	d := events.UnknownSkillDescription()
	if description != "unknown" {
		d = storetest.Must(events.ParseSkillDescription(description))
	}
	return events.CatalogedSkill{
		Name:        storetest.Must(events.ParseSkillName(name)),
		Description: d,
		Path:        path("/w/.agents/skills/" + name + "/SKILL.md"),
		SHA256:      events.HashOf([]byte(text)),
	}
}

func catalog(skills ...events.CatalogedSkill) events.SkillCatalog {
	return storetest.Must(events.NewSkillCatalog(skills))
}

type world struct {
	files   map[string]string
	catalog []events.CatalogedSkill
}

func (w world) observer() Observer {
	return Observer{
		Read: func(p events.FilePath) File {
			text, ok := w.files[p.String()]
			return File{Present: ok && strings.TrimSpace(text) != "", Text: text}
		},
		Catalog: func(events.Dir) []events.CatalogedSkill { return w.catalog },
	}
}

func send(t *testing.T, store *core.EventStore, w world) int {
	t.Helper()
	n := 100
	newID := func() (events.MessageID, error) {
		n++
		return events.ParseMessageID(fmt.Sprintf("00000000-0000-7000-8000-%012d", n))
	}
	sent, err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), Parse(theSession, newID), w.observer())
	if err != nil {
		t.Fatal(err)
	}
	return sent
}

func messages(t *testing.T, store *core.EventStore) []string {
	t.Helper()
	var texts []string
	for _, e := range storetest.Saved(t, store) {
		if e.Type == "message-received.v1" {
			m := storetest.Must(core.Decode[events.MessageReceived](e.Data))
			texts = append(texts, m.From.String()+": "+m.Text.String())
		}
	}
	return texts
}

func TestAnEditedFileIsSentOnceWithItsNewFullText(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), loaded([]events.LoadedFile{file("/w/AGENTS.md", "Old.\n")}, catalog()))

	if sent := send(t, store, world{files: map[string]string{"/w/AGENTS.md": "Old.\n"}}); sent != 0 {
		t.Fatalf("an unchanged file sent %d messages", sent)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "context-loaded.v1")

	edited := world{files: map[string]string{"/w/AGENTS.md": "New.\n"}}
	if sent := send(t, store, edited); sent != 1 {
		t.Fatalf("sent %d messages, want 1", sent)
	}
	if sent := send(t, store, edited); sent != 0 {
		t.Fatalf("the same change was sent again")
	}
	want := []string{notice("/w/AGENTS.md")}
	if got := messages(t, store); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
	saved := storetest.Saved(t, store)
	last := saved[len(saved)-1]
	if want := `{"sessionId":"` + sessionID + `","files":[{"path":"/w/AGENTS.md","sha256":"` + events.HashOf([]byte("New.\n")).String() + `"}],"skills":"none"}`; last.Type != "context-loaded.v1" || string(last.Data) != want {
		t.Errorf("got %s %s, want %s", last.Type, last.Data, want)
	}
}

func TestAFileGoneOrBlankSendsNothingAndOneThatComesBackChangedIsSent(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), loaded([]events.LoadedFile{file("/w/plan.md", "Plan.\n")}, catalog()))

	send(t, store, world{files: map[string]string{}})
	send(t, store, world{files: map[string]string{"/w/plan.md": "\n"}})
	send(t, store, world{files: map[string]string{"/w/plan.md": "Plan.\n"}})
	storetest.AssertSavedTypes(t, store, "session-created.v1", "context-loaded.v1")

	send(t, store, world{files: map[string]string{"/w/plan.md": "Plan B.\n"}})
	if got := messages(t, store); len(got) != 1 || got[0] != notice("/w/plan.md") {
		t.Errorf("got %q", got)
	}
}

func TestAnUnknownHashCountsAsChanged(t *testing.T) {
	store := storetest.NewStore(t)
	past := events.LoadedFile{Path: path("/w/AGENTS.md"), SHA256: events.UnknownHash()}
	storetest.Given(t, store, storetest.SessionCreated(sessionID), loaded([]events.LoadedFile{past}, catalog()))

	if sent := send(t, store, world{files: map[string]string{"/w/AGENTS.md": "Rules.\n"}}); sent != 1 {
		t.Errorf("sent %d, want 1", sent)
	}
}

func TestACatalogChangeGetsAShortNoticeAndTheNewCatalogIsRecorded(t *testing.T) {
	store := storetest.NewStore(t)
	review, notes := skill("review", "Review code.", "Review v1"), skill("notes", "Take notes.", "Notes v1")
	storetest.Given(t, store, storetest.SessionCreated(sessionID), loaded(nil, catalog(review, notes)))

	if sent := send(t, store, world{catalog: []events.CatalogedSkill{review, notes}}); sent != 0 {
		t.Fatalf("an unchanged catalog sent %d", sent)
	}
	edited := skill("review", "Review it all.", "Review v2")
	deploy := skill("deploy", "Ship it.", "Deploy v1")
	if sent := send(t, store, world{catalog: []events.CatalogedSkill{edited, deploy}}); sent != 1 {
		t.Fatalf("sent %d, want 1", sent)
	}
	want := "system: Your skill catalog changed (load a skill with `hark skill add NAME`):\n- changed review: Review it all.\n- added deploy: Ship it.\n- removed notes"
	if got := messages(t, store); len(got) != 1 || got[0] != want {
		t.Errorf("got %q, want %q", got, want)
	}
	saved := storetest.Saved(t, store)
	last := storetest.Must(core.Decode[events.ContextLoaded](saved[len(saved)-1].Data))
	if skills, ok := last.Skills.Skills(); !ok || len(skills) != 2 || skills[0] != edited || skills[1] != deploy {
		t.Errorf("recorded %+v", skills)
	}
}

func TestABodyEditIsNoNewsButItsHashIsRecorded(t *testing.T) {
	store := storetest.NewStore(t)
	review := skill("review", "Review code.", "Review v1")
	storetest.Given(t, store, storetest.SessionCreated(sessionID), loaded(nil, catalog(review)))

	edited := skill("review", "Review code.", "Review v2")
	if sent := send(t, store, world{catalog: []events.CatalogedSkill{edited}}); sent != 0 {
		t.Fatalf("a body edit sent %d", sent)
	}
	saved := storetest.Saved(t, store)
	last := storetest.Must(core.Decode[events.ContextLoaded](saved[len(saved)-1].Data))
	if skills, _ := last.Skills.Skills(); len(skills) != 1 || skills[0] != edited {
		t.Errorf("the new hash was not recorded: %+v", last)
	}
	if sent := send(t, store, world{catalog: []events.CatalogedSkill{edited}}); sent != 0 || len(storetest.Saved(t, store)) != len(saved) {
		t.Errorf("an unchanged catalog was recorded again")
	}
}

func TestUnknownDescriptionsReportOnlyAddedAndRemovedSkills(t *testing.T) {
	store := storetest.NewStore(t)
	review, notes := skill("review", "unknown", "Review v1"), skill("notes", "unknown", "Notes v1")
	storetest.Given(t, store, storetest.SessionCreated(sessionID), loaded(nil, catalog(review, notes)))

	now := []events.CatalogedSkill{skill("review", "Review code.", "Review v2"), skill("deploy", "Ship it.", "Deploy v1")}
	send(t, store, world{catalog: now})

	want := "system: Your skill catalog changed (load a skill with `hark skill add NAME`):\n- added deploy: Ship it.\n- removed notes"
	if got := messages(t, store); len(got) != 1 || got[0] != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestASkillAddedWithSkillAddIsSentAsAFileNotInTheNotice(t *testing.T) {
	store := storetest.NewStore(t)
	review := skill("review", "Review code.", "Review v1")
	storetest.Given(t, store, storetest.SessionCreated(sessionID), loaded(nil, catalog(review)), loaded([]events.LoadedFile{{Path: review.Path, SHA256: review.SHA256}}, events.NoSkillCatalog()))

	edited := skill("review", "Review it all.", "Review v2")
	send(t, store, world{files: map[string]string{review.Path.String(): "Review v2"}, catalog: []events.CatalogedSkill{edited}})

	want := []string{notice("/w/.agents/skills/review/SKILL.md")}
	if got := messages(t, store); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
	saved := storetest.Saved(t, store)
	last := storetest.Must(core.Decode[events.ContextLoaded](saved[len(saved)-1].Data))
	if skills, _ := last.Skills.Skills(); len(skills) != 1 || skills[0] != edited {
		t.Errorf("the catalog was not recorded: %+v", last)
	}
}

func TestASkillCreatedAndAddedMidTurnIsNotAnnouncedAsAdded(t *testing.T) {
	store := storetest.NewStore(t)
	deploy := skill("deploy", "Ship it.", "Deploy v1")
	storetest.Given(t, store, storetest.SessionCreated(sessionID), loaded(nil, catalog()), loaded([]events.LoadedFile{{Path: deploy.Path, SHA256: deploy.SHA256}}, events.NoSkillCatalog()))

	if sent := send(t, store, world{files: map[string]string{deploy.Path.String(): "Deploy v1"}, catalog: []events.CatalogedSkill{deploy}}); sent != 0 {
		t.Errorf("sent %d, want none: %q", sent, messages(t, store))
	}
}

func TestAKilledOrArchivedSessionGetsNothing(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), loaded([]events.LoadedFile{file("/w/AGENTS.md", "Old.\n")}, catalog()), events.SessionArchived{SessionID: theSession})
	newID := func() (events.MessageID, error) { return events.ParseMessageID("00000000-0000-7000-8000-000000000101") }
	if _, err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), Parse(theSession, newID), world{files: map[string]string{"/w/AGENTS.md": "New.\n"}}.observer()); err == nil {
		t.Error("an archived session got its changes")
	}
}

func TestAFileThatIsNotUTF8IsNamedOnceWithoutItsTextAndTheOthersStillGo(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), loaded([]events.LoadedFile{file("/w/a.md", "A.\n"), file("/w/b.md", "B.\n")}, catalog()))

	latin1 := world{files: map[string]string{"/w/a.md": "caf\xe9\n", "/w/b.md": "B2.\n"}}
	if sent := send(t, store, latin1); sent != 2 {
		t.Fatalf("sent %d, want 2", sent)
	}
	if sent := send(t, store, latin1); sent != 0 {
		t.Fatalf("the same change was sent again")
	}
	want := []string{
		"system: File /w/a.md changed, but it is not UTF-8 text, so it can't be shown here.",
		notice("/w/b.md"),
	}
	if got := messages(t, store); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
}

func notice(path string) string {
	return "system: File " + path + " changed since you loaded it. Before you act on instructions from it, reload it with `hark context add " + path + "`."
}

func linking(t *testing.T, store *core.EventStore) []string {
	t.Helper()
	var got []string
	for _, e := range storetest.Saved(t, store)[2:] {
		got = append(got, e.Type+" "+string(e.Data))
	}
	return got
}

func TestEachMessageIsFollowedByTheEventThatSaysWhatItTold(t *testing.T) {
	store := storetest.NewStore(t)
	review, notes := skill("review", "Review code.", "Review v1"), skill("notes", "Take notes.", "Notes v1")
	storetest.Given(t, store, storetest.SessionCreated(sessionID), loaded([]events.LoadedFile{file("/w/a.md", "A.\n"), file("/w/b.bin", "B.\n")}, catalog(review, notes)))

	deploy := skill("deploy", "Ship it.", "Deploy v1")
	world := world{
		files:   map[string]string{"/w/a.md": "A2.\n", "/w/b.bin": "caf\xe9\n"},
		catalog: []events.CatalogedSkill{skill("review", "Review it.", "Review v2"), deploy},
	}
	if sent := send(t, store, world); sent != 3 {
		t.Fatalf("sent %d, want 3", sent)
	}
	msg := func(n int) string { return fmt.Sprintf(`"messageId":"00000000-0000-7000-8000-%012d"`, n) }
	got := linking(t, store)
	if len(got) != 7 {
		t.Fatalf("got %d events: %q", len(got), got)
	}
	want := []string{
		"message-received.v1 ",
		`file-change-sent.v1 {"sessionId":"` + sessionID + `",` + msg(101) + `,"path":"/w/a.md","content":"text"}`,
		"message-received.v1 ",
		`file-change-sent.v1 {"sessionId":"` + sessionID + `",` + msg(102) + `,"path":"/w/b.bin","content":"not-text"}`,
		"message-received.v1 ",
		`catalog-change-sent.v1 {"sessionId":"` + sessionID + `",` + msg(103) + `,"added":["deploy"],"changed":["review"],"removed":["notes"]}`,
		"context-loaded.v1 ",
	}
	for i := range want {
		received := want[i] == "message-received.v1 "
		if !strings.HasPrefix(got[i], want[i]) || received && !strings.Contains(got[i], msg(101+i/2)) {
			t.Errorf("event %d: got %s, want %s", i, got[i], want[i])
		}
	}
}

func TestACatalogNoticeThatOnlyLeftOutWatchedSkillsSendsNoLinkingEvent(t *testing.T) {
	store := storetest.NewStore(t)
	review := skill("review", "Review code.", "Review v1")
	storetest.Given(t, store, storetest.SessionCreated(sessionID), loaded(nil, catalog(review)), loaded([]events.LoadedFile{{Path: review.Path, SHA256: review.SHA256}}, events.NoSkillCatalog()))

	send(t, store, world{files: map[string]string{review.Path.String(): "Review v2"}, catalog: []events.CatalogedSkill{skill("review", "Review it.", "Review v2")}})
	storetest.AssertSavedTypes(t, store, "session-created.v1", "context-loaded.v1", "context-loaded.v1", "message-received.v1", "file-change-sent.v1", "context-loaded.v1")
}
