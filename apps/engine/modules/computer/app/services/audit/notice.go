package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// NoticeCommand says that an earlier run left a command under way.
type NoticeCommand struct{}

// NoticeResult reports whether this call wrote the notice to disk.
type NoticeResult struct{ Recorded bool }

// Notice writes the notice of each interrupted command once. Only a log that was
// read whole can tell that a notice is not there yet. It settles, replays and
// changes nothing of the commands themselves.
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
	if read.Incomplete {
		return &NoticeResult{}, nil
	}
	commands := map[string]int64{}
	if s.Interrupted != nil {
		for key, began := range s.Interrupted() {
			commands[key] = began.UnixMilli()
		}
	}
	missing := audit.Unnoticed(read.Entries, commands, now, s.Limits.Cutoff(now))
	// The desktop knows of commands that the journal does not name: one notice
	// stands for all of them.
	if len(commands) == 0 && !audit.Noticed(read.Entries) {
		missing = []string{s.Repository.NewID()}
	}
	result := &NoticeResult{}
	for _, id := range missing {
		if !s.appendOwn(audit.Interrupted(id, now)) {
			// The notice is of an unknown outcome: a lost one is counted as such.
			s.count(audit.Counters{UnrecordedUncertainEntries: 1})
			return result, nil
		}
		result.Recorded = true
	}
	return result, nil
}

// Notice is that of the log.
func (l *Lifetime) Notice(ctx context.Context, command NoticeCommand) (*NoticeResult, error) {
	return writing(ctx, l.calls, func(ctx context.Context, _ func() bool) (*NoticeResult, error) { return l.Log.Notice(ctx, command) })
}
