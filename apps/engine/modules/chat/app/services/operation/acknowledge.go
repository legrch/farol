package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// AcknowledgeCommand says that a retained result was delivered.
type AcknowledgeCommand struct {
	Journal operation.Journal
	ID      string
}

type AcknowledgeResult struct{ Record operation.Record }

// Acknowledge ends an operation. That of a deep test takes the lease; the shared
// journal's takes none.
func (s *Service) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) (*AcknowledgeResult, error) {
	record, _, err := s.apply(ctx, cmd.ID, change{
		journal: cmd.Journal, leased: cmd.Journal.Deep(),
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Acknowledge(held, found, cmd.ID, at)
		},
	})
	if err != nil {
		return nil, err
	}
	return &AcknowledgeResult{record}, nil
}

// DiscardCommand gives up a preview.
type DiscardCommand struct {
	Journal operation.Journal
	ID      string
}

type DiscardResult struct{ Record operation.Record }

// Discard ends a preview that was never sent.
func (s *Service) Discard(ctx context.Context, cmd DiscardCommand) (*DiscardResult, error) {
	record, _, err := s.apply(ctx, cmd.ID, change{
		journal: cmd.Journal,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Discard(held, found, cmd.ID, at)
		},
	})
	if err != nil {
		return nil, err
	}
	return &DiscardResult{record}, nil
}

// DismissCommand is the owner's reset of the conversation.
type DismissCommand struct{}

type DismissResult struct {
	Record operation.Record
	// Dismissed names the operation this call gave up, or none.
	Dismissed string
}

// Dismiss gives up the delivery of an unsettled operation of the shared journal,
// so that no later start takes its conversation up again. It is the owner's act,
// not the restart's, so it is made also on a journal that a fresh start keeps
// closed. It takes no lease and writes nothing when nothing is unsettled.
func (s *Service) Dismiss(ctx context.Context, _ DismissCommand) (*DismissResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	record, wrote, err := s.step(ctx, change{rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
		next, write := operation.Dismiss(held, found, at)
		return next, write, nil
	}})
	// A record that was only read is not yet one that survives a crash.
	if err == nil && !wrote && record.ID != "" && s.parts.Records.Persist(context.WithoutCancel(ctx), operation.Journal{}) != nil {
		err = ErrUnconfirmed
	}
	if err != nil {
		return nil, err
	}
	result := &DismissResult{Record: record}
	if wrote {
		result.Dismissed = record.ID
	}
	return result, nil
}
