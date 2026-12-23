package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/chat/domain/operation"
)

// RecoverCommand reads the shared journal back at the start of the app. Fresh is
// a start that keeps the history of an earlier one as it is.
type RecoverCommand struct{ Fresh bool }

// RecoverResult has the result that still waits for delivery, if Outstanding.
type RecoverResult struct {
	Record      operation.Record
	Outstanding bool
}

// Recover opens the shared journal for changes, once. It sends nothing: a
// preview is discarded and an intent without a result is retained as unknown. A
// fresh start changes nothing, delivers nothing and, over any record, takes no
// change. A recovery that fails leaves the journal closed.
func (s *Service) Recover(ctx context.Context, cmd RecoverCommand) (*RecoverResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if ctx.Err() != nil || s.shared.ran {
		return nil, ErrUnavailable
	}
	s.shared.ran = true
	if cmd.Fresh {
		_, found, err := s.parts.Records.Load(ctx, operation.Journal{})
		if err != nil {
			return nil, unread(err)
		}
		s.shared.writable = !found
		return &RecoverResult{}, nil
	}
	record, outstanding, _, err := s.restarted(ctx, operation.Journal{}, false)
	if err != nil {
		return nil, err
	}
	s.shared.writable = true
	result := &RecoverResult{Outstanding: outstanding}
	if outstanding {
		result.Record = record
	}
	return result, nil
}

// RecoverDeepCommand reads every deep-test attempt back.
type RecoverDeepCommand struct{}

// RecoverDeepResult has the attempts that wait for delivery, in the order of
// their names.
type RecoverDeepResult struct{ Outstanding []operation.Record }

// RecoverDeep opens the deep-test journals for changes, once. A failure leaves
// them closed. Attempts recovered before it stay recovered, so one that follows a
// change is answered as unproven and never as refused.
func (s *Service) RecoverDeep(ctx context.Context, _ RecoverDeepCommand) (*RecoverDeepResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if ctx.Err() != nil || s.deep.ran {
		return nil, ErrUnavailable
	}
	s.deep.ran = true
	history, err := s.parts.Records.History(ctx)
	if err != nil {
		return nil, ErrRecovery
	}
	result, changed := &RecoverDeepResult{}, false
	for _, attempt := range history.Records {
		if attempt.Phase == operation.Acknowledged {
			continue
		}
		record, outstanding, wrote, err := s.restarted(ctx, operation.Journal{Attempt: attempt.ID}, true)
		if err != nil {
			if changed {
				return nil, ErrUnconfirmed
			}
			return nil, err
		}
		changed = changed || wrote
		if outstanding {
			result.Outstanding = append(result.Outstanding, record)
		}
	}
	s.deep.writable = true
	return result, nil
}

// restarted makes of one journal what a restart makes of it; wrote says that it
// changed the record. The gate is held.
func (s *Service) restarted(ctx context.Context, journal operation.Journal, leased bool) (record operation.Record, outstanding, wrote bool, err error) {
	record, wrote, err = s.step(ctx, change{
		journal: journal, leased: leased,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			next, write, waiting := operation.Recover(held, found, at)
			outstanding = waiting
			return next, write, nil
		},
	})
	return record, outstanding, wrote, err
}
