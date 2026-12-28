package loop

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/messages/send_message"
	"github.com/david/hark/hark-server/internal/sessions"
)

type notice struct {
	position int64
	to, from events.SessionID
	text     string
	legacy   events.MessageID
}

// noticeID is derived from the event's position and the subscriber, so a notice that was already delivered is
// recognised after a restart.
func noticeID(position int64, to events.SessionID) events.MessageID {
	return hashedID("hark notice " + strconv.FormatInt(position, 10) + " " + to.String())
}

// legacyNoticeID is the ID notices had when an event had at most one subscriber; recognising it keeps an upgraded
// server from sending those again.
func legacyNoticeID(position int64) events.MessageID {
	return hashedID("hark notice " + strconv.FormatInt(position, 10))
}

func hashedID(seed string) events.MessageID {
	messageID, _ := events.NewMessageID(events.HashedID(seed))
	return messageID
}

// noticeDue decides from the log alone, so a restart decides the same: a notice is never due to a subscriber that
// was killed or archived before the event, even once it is unarchived.
func (s *state) noticeDue(from events.SessionID, stored core.StoredEvent) error {
	p := s.sessions[from]
	if p == nil {
		return nil
	}
	for to, subscribed := range p.subscribers {
		if !subscribed.Matches(stored) {
			continue
		}
		if q := s.sessions[to]; q != nil && (q.killedBy != nil || q.archived) {
			continue
		}
		text, err := events.NoticeText(stored)
		if err != nil {
			return err
		}
		s.notices[noticeID(stored.Position, to)] = notice{position: stored.Position, to: to, from: from, text: text, legacy: legacyNoticeID(stored.Position)}
	}
	return nil
}

func (s *state) delivered(to events.SessionID, id events.MessageID) {
	delete(s.notices, id)
	maps.DeleteFunc(s.notices, func(_ events.MessageID, n notice) bool { return n.legacy == id && n.to == to })
}

func (s *state) dropNotices(to events.SessionID) {
	maps.DeleteFunc(s.notices, func(_ events.MessageID, n notice) bool { return n.to == to })
}

func (s *state) dropNoticesFrom(from, to events.SessionID) {
	maps.DeleteFunc(s.notices, func(_ events.MessageID, n notice) bool { return n.from == from && n.to == to })
}

func (m *Manager) deliver(notices map[events.MessageID]notice) {
	ids := slices.SortedFunc(maps.Keys(notices), func(a, b events.MessageID) int {
		return cmp.Or(cmp.Compare(notices[a].position, notices[b].position), cmp.Compare(notices[a].to.String(), notices[b].to.String()))
	})
	for _, id := range ids {
		n := notices[id]
		command, err := send_message.Parse(n.to, id.String(), n.text, nil)
		if err == nil {
			err = send_message.Handle(m.ctx, m.cfg.Store, n.from.Actor(), notifyClient, command)
		}
		var killed sessions.ErrKilled
		var archived sessions.ErrArchived
		var missing sessions.ErrNotFound
		switch {
		case err == nil, errors.Is(err, send_message.ErrMessageExists), errors.As(err, &killed), errors.As(err, &archived), errors.As(err, &missing):
			delete(notices, id)
		case m.ctx.Err() == nil:
			m.cfg.Log.Error("delivering a notice failed", "session", n.to, "from", n.from, "err", err)
			time.AfterFunc(time.Second, m.wakeUp)
		}
	}
}

var notifyClient, _ = core.ParseClientLabel("notify")
