package loop

import (
	"cmp"
	"maps"
	"slices"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

func replay(t *testing.T, log ...core.Event) *state {
	t.Helper()
	s := &state{sessions: map[events.SessionID]*projection{}, notices: map[events.MessageID]notice{}}
	var batch []core.StoredEvent
	for i, e := range log {
		data := storetest.Must(core.Encode(e))
		batch = append(batch, core.StoredEvent{Position: int64(i + 1), Type: e.Type(), Data: data, Metadata: []byte(`{"actor":"system","client":"none"}`)})
	}
	if err := s.apply(batch); err != nil {
		t.Fatal(err)
	}
	return s
}

func noticeTargets(s *state) []events.SessionID {
	var to []events.SessionID
	for _, n := range s.notices {
		to = append(to, n.to)
	}
	slices.SortFunc(to, func(a, b events.SessionID) int { return cmp.Compare(a.String(), b.String()) })
	return to
}

var (
	publisher = storetest.Must(events.ParseSessionID("00000000-0000-7000-8000-0000000000a1"))
	first     = storetest.Must(events.ParseSessionID("00000000-0000-7000-8000-0000000000b1"))
	second    = storetest.Must(events.ParseSessionID("00000000-0000-7000-8000-0000000000b2"))
	aTurn     = storetest.Must(events.ParseTurnID("00000000-0000-7000-8000-0000000000c1"))
)

func subscribedTo(subscriber events.SessionID) events.Subscribed {
	return events.Subscribed{SessionID: publisher, Subscriber: subscriber, Events: events.DefaultSubscribedEvents()}
}

func received(to events.SessionID, id events.MessageID) events.MessageReceived {
	return events.MessageReceived{SessionID: to, MessageID: id, From: storetest.Must(events.ParseSender("session:" + publisher.String())), Text: storetest.Must(events.ParseMessageText("notice")), Images: events.NoImages()}
}

func TestEachSubscriberGetsItsOwnNotice(t *testing.T) {
	s := replay(t, subscribedTo(first), subscribedTo(second), storetest.TurnEnded(publisher, aTurn))
	if got := noticeTargets(s); !slices.Equal(got, []events.SessionID{first, second}) {
		t.Fatalf("got notices to %v", got)
	}
	if ids := slices.Collect(maps.Keys(s.notices)); ids[0] == ids[1] {
		t.Errorf("both notices have the ID %s", ids[0])
	}
}

func TestAnUnsubscribedSessionGetsNothingNotEvenANoticeAlreadyDue(t *testing.T) {
	s := replay(t, subscribedTo(first), subscribedTo(second), storetest.TurnEnded(publisher, aTurn),
		events.Unsubscribed{SessionID: publisher, Subscriber: first})
	if got := noticeTargets(s); !slices.Equal(got, []events.SessionID{second}) {
		t.Errorf("got notices to %v, want only %s", got, second)
	}
}

func TestANoticeDeliveredUnderItsOldIDIsNotSentAgain(t *testing.T) {
	s := replay(t, subscribedTo(first), storetest.TurnEnded(publisher, aTurn), received(first, legacyNoticeID(2)))
	if len(s.notices) != 0 {
		t.Errorf("got %d notices due, want none", len(s.notices))
	}
	s = replay(t, subscribedTo(first), storetest.TurnEnded(publisher, aTurn), received(first, noticeID(2, first)))
	if len(s.notices) != 0 {
		t.Errorf("got %d notices due, want none", len(s.notices))
	}
}
