package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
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
// fresh start delivers nothing and only discards a preview: over a record that is
// not settled it changes nothing and takes no change. A recovery that fails
// leaves the journal closed.
func (s *Service) Recover(ctx context.Context, cmd RecoverCommand) (*RecoverResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if ctx.Err() != nil || s.shared.ran {
		return nil, ErrUnavailable
	}
	s.shared.ran = true
	if cmd.Fresh {
		settled, err := s.reopened(ctx)
		if err != nil {
			return nil, err
		}
		s.shared.writable = settled
		return &RecoverResult{}, nil
	}
	record, outstanding, _, err := s.restarted(ctx, operation.Journal{}, nil)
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

// reopened makes of the shared journal what a start that keeps its history
// makes of it, and answers whether it takes changes. The gate is held.
func (s *Service) reopened(ctx context.Context) (settled bool, err error) {
	_, _, err = s.step(ctx, change{
		preview: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			next, write, free := operation.Reopen(held, found, at)
			settled = free
			return next, write, nil
		},
	})
	return settled, err
}

// RecoverDeepCommand reads every deep-test attempt back.
type RecoverDeepCommand struct{}

// RecoverDeepResult has the attempts that wait for delivery, in the order of
// their names.
type RecoverDeepResult struct{ Outstanding []operation.Record }

// RecoverDeep opens the deep-test journals for changes, once. It writes only
// the attempts that were prepared or intended, all under one hold of the lease;
// the others are only read. A failure leaves them closed. Attempts recovered
// before it stay recovered, so one that follows a change is answered as unproven
// and never as refused.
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
	var hold client.Hold
	defer func() {
		if hold != nil {
			s.release(hold)
		}
	}()
	for _, attempt := range history.Records {
		switch attempt.Phase {
		case operation.Acknowledged:
			continue
		case operation.Retained:
			result.Outstanding = append(result.Outstanding, attempt)
			continue
		}
		if hold == nil {
			// Nothing was written yet, so this refusal stands.
			if hold, err = s.exclude(ctx); err != nil {
				return nil, err
			}
		}
		record, outstanding, wrote, err := s.restarted(ctx, operation.Journal{Attempt: attempt.ID}, hold)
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

// restarted makes of one journal what a restart makes of it, under the hold if
// the journal needs one; wrote says that it changed the record. The gate is held.
func (s *Service) restarted(ctx context.Context, journal operation.Journal, hold client.Hold) (record operation.Record, outstanding, wrote bool, err error) {
	record, wrote, err = s.step(ctx, change{
		journal: journal, hold: hold, preview: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			next, write, waiting := operation.Recover(held, found, at)
			outstanding = waiting
			return next, write, nil
		},
	})
	return record, outstanding, wrote, err
}
