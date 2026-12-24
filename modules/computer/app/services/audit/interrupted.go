package audit

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/audit"
)

// NoticeCommand says that an earlier run left a command under way.
type NoticeCommand struct{}

// NoticeResult reports whether this call wrote the notice to disk.
type NoticeResult struct{ Recorded bool }

// Notice writes the notice of an interrupted command once, and again only for
// one that began after the last notice. Only a log that was read whole can tell
// that the notice is not there yet. It settles, replays and changes nothing of
// the command itself.
func (s *Service) Notice(ctx context.Context, _ NoticeCommand) (*NoticeResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	read, now := s.read(s.current()), s.Clock.Now().UnixMilli()
	var since int64
	// A time to come, of a clock that was set back, orders nothing: with it every
	// start would write one more notice.
	if s.Interrupted != nil {
		if at := s.Interrupted().UnixMilli(); at <= now {
			since = at
		}
	}
	if read.Incomplete || audit.Noticed(read.Entries, since) {
		return &NoticeResult{}, nil
	}
	if !s.appendOwn(audit.Interrupted(s.Repository.NewID(), now)) {
		// The notice is of an unknown outcome: a lost one is counted as such.
		s.count(audit.Counters{UnrecordedUncertainEntries: 1})
		return &NoticeResult{}, nil
	}
	return &NoticeResult{Recorded: true}, nil
}
