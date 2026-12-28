package add_skill

import (
	"errors"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

const (
	sessionID = "00000000-0000-7000-8000-000000000001"
	otherID   = "00000000-0000-7000-8000-000000000009"
	callID    = "00000000-0000-7000-8000-000000000003"
)

var (
	session = storetest.Must(events.ParseSessionID(sessionID))
	other   = storetest.Must(events.ParseSessionID(otherID))
	theTurn = storetest.Must(events.ParseTurnID("00000000-0000-7000-8000-000000000002"))
	theCall = storetest.Must(events.ParseToolCallID(callID))
)

func TestAddingASkillOnThePathInARunningCallRecordsItAndItsFile(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), cataloged(session), started(session), requested(session))

	if _, err := add(t, store, "review", nil); err != nil {
		t.Fatal(err)
	}

	saved := storetest.Saved(t, store)
	got := saved[len(saved)-2]
	want := `{"sessionId":"` + sessionID + `","turnId":"00000000-0000-7000-8000-000000000002","toolCallId":"` + callID + `","skill":"review","path":"/w/.agents/skills/review/SKILL.md"}`
	if got.Type != "skill-added.v1" || string(got.Data) != want {
		t.Errorf("got %s %s, want skill-added.v1 %s", got.Type, got.Data, want)
	}
	got = saved[len(saved)-1]
	want = `{"sessionId":"` + sessionID + `","files":[{"path":"/w/.agents/skills/review/SKILL.md","sha256":"` + events.HashOf([]byte("# Review\n")).String() + `"}],"skills":"none"}`
	if got.Type != "context-loaded.v1" || string(got.Data) != want {
		t.Errorf("got %s %s, want context-loaded.v1 %s", got.Type, got.Data, want)
	}
}

func TestAnUnknownSkillIsRefusedNamingTheKnownOnes(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), cataloged(session), started(session), requested(session))

	_, err := add(t, store, "deploy", nil)
	var unknown ErrUnknownSkill
	if !errors.As(err, &unknown) || err.Error() != `no skill "deploy" (skills: review)` {
		t.Errorf("got %v", err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "context-loaded.v1", "turn-started.v1", "tool-call-requested.v1")
}

func TestASessionWithNoSkillsOnItsPathHasNone(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started(session), requested(session))

	if _, err := addOn(t, store, "review", nil, nil); err == nil || err.Error() != `no skill "review": there are no skills` {
		t.Errorf("got %v", err)
	}
}

func TestTheSkillsPathWinsOverTheRecordedCatalog(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), cataloged(session), started(session), requested(session))
	renamed := []events.CatalogedSkill{onPath("critique")}

	added, err := addOn(t, store, "critique", renamed, nil)
	if err != nil || added.Skill.String() != "critique" || added.Path != renamed[0].Path {
		t.Errorf("a skill only on the path: got %+v, %v", added, err)
	}
	if _, err := addOn(t, store, "review", renamed, nil); err == nil || err.Error() != `no skill "review": it was removed or renamed since this session started (skills: critique)` {
		t.Errorf("a skill only in the recorded catalog: got %v", err)
	}
}

func TestTheSkillsPathIsTheSessionsOwnCwd(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started(session), requested(session))
	var asked events.Dir
	command := storetest.Must(Parse(session, callID, "review"))
	_, err := Handle(t.Context(), store, session.Actor(), core.NoClient(), command,
		func(cwd events.Dir) ([]events.CatalogedSkill, error) {
			asked = cwd
			return []events.CatalogedSkill{onPath("review")}, nil
		},
		func(path events.FilePath) (events.LoadedFile, error) {
			return events.LoadedFile{Path: path, SHA256: events.UnknownHash()}, nil
		},
	)
	if err != nil || asked.String() != storetest.SessionCreated(sessionID).Cwd.String() {
		t.Errorf("searched %q, %v", asked, err)
	}
}

func TestACallOfAnotherSessionOrAFinishedOneIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(otherID), cataloged(session), started(other), requested(other))
	if _, err := add(t, store, "review", nil); !errors.Is(err, ErrUnknownCall) {
		t.Errorf("another session's call: got %v, want ErrUnknownCall", err)
	}

	store = storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), cataloged(session), started(session), requested(session), completed(session))
	if _, err := add(t, store, "review", nil); !errors.Is(err, ErrCallFinished) {
		t.Errorf("a finished call: got %v, want ErrCallFinished", err)
	}
}

func TestASkillThatCannotBeLoadedRecordsNothing(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), cataloged(session), started(session), requested(session))

	failed := errors.New("unreadable")
	if _, err := add(t, store, "review", failed); !errors.Is(err, failed) {
		t.Errorf("got %v", err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "context-loaded.v1", "turn-started.v1", "tool-call-requested.v1")
}

func TestParseNeedsTheToolCall(t *testing.T) {
	for _, id := range []string{"", "x"} {
		if _, err := Parse(session, id, "review"); err == nil {
			t.Errorf("Parse(%q) succeeded", id)
		}
	}
}

func add(t *testing.T, store *core.EventStore, name string, loadErr error) (events.SkillAdded, error) {
	t.Helper()
	return addOn(t, store, name, []events.CatalogedSkill{onPath("review")}, loadErr)
}

func addOn(t *testing.T, store *core.EventStore, name string, skills []events.CatalogedSkill, loadErr error) (events.SkillAdded, error) {
	t.Helper()
	command := storetest.Must(Parse(session, callID, name))
	return Handle(t.Context(), store, session.Actor(), core.NoClient(), command,
		func(events.Dir) ([]events.CatalogedSkill, error) { return skills, nil },
		func(path events.FilePath) (events.LoadedFile, error) {
			return events.LoadedFile{Path: path, SHA256: events.HashOf([]byte("# Review\n"))}, loadErr
		})
}

func onPath(name string) events.CatalogedSkill {
	return events.CatalogedSkill{
		Name:        storetest.Must(events.ParseSkillName(name)),
		Description: storetest.Must(events.ParseSkillDescription("Use " + name + ".")),
		Path:        storetest.Must(events.ParseFilePath("/w/.agents/skills/" + name + "/SKILL.md")),
		SHA256:      events.HashOf([]byte(name)),
	}
}

func cataloged(id events.SessionID) events.ContextLoaded {
	return loaded(id, storetest.Must(events.NewSkillCatalog([]events.CatalogedSkill{{
		Name:        storetest.Must(events.ParseSkillName("review")),
		Description: events.UnknownSkillDescription(),
		Path:        storetest.Must(events.ParseFilePath("/w/.agents/skills/review/SKILL.md")),
		SHA256:      events.UnknownHash(),
	}})))
}

func loaded(id events.SessionID, skills events.SkillCatalog) events.ContextLoaded {
	return events.ContextLoaded{SessionID: id, Files: storetest.Must(events.NewLoadedFiles(nil)), Skills: skills}
}

func started(id events.SessionID) events.TurnStarted {
	message := storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-000000000004"))
	return events.TurnStarted{SessionID: id, TurnID: theTurn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))}
}

func requested(id events.SessionID) events.ToolCallRequested {
	return events.ToolCallRequested{
		SessionID:   id,
		TurnID:      theTurn,
		ToolCallID:  theCall,
		Command:     storetest.Must(events.ParseCommand("hark skill add review")),
		Description: storetest.Must(events.ParseDescription("Load the review skill")),
		Env:         storetest.Must(events.NewEnv(nil)),
		Stdin:       events.NewText(""),
	}
}

func completed(id events.SessionID) events.ToolCallCompleted {
	return events.ToolCallCompleted{
		SessionID:  id,
		TurnID:     theTurn,
		ToolCallID: theCall,
		ExitCode:   storetest.Must(events.NewExitCode(0)),
		Stdout:     events.NewText(""),
		Stderr:     events.NewText(""),
	}
}
