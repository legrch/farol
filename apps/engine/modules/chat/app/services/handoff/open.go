package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// OpenCommand selects how the journal of one backend opens. Binding is that
// backend's own, and the drain witness is the trusted host's.
type OpenCommand struct {
	Mode                       handoff.StoreMode
	Binding                    handoff.Binding
	PreviousHostDrainConfirmed bool
}

// Opening binds the journal and attempt source to this start.
type Opening struct {
	service    *Service
	journal    repo.JournalOpening
	newAttempt func() (string, error)
}

func OpenWith(s *Service, opening repo.JournalOpening, newAttempt func() (string, error)) Opening {
	return Opening{s, opening, newAttempt}
}

// OpenResult carries the history origin of a consumed predecessor; first
// provisioning has none.
type OpenResult struct{ History *HistoryOrigin }

// Open opens this backend's journal after checking the handoff head against the
// store mode. First provisioning needs a never-used handoff. Every other start
// consumes exactly the recorded terminated handoff for a new generation. Each
// refusal precedes every write, and no failure is retried or answered by the
// other mode.
func (s Opening) Open(ctx context.Context, cmd OpenCommand) (*OpenResult, error) {
	head, err := s.service.store.Load(ctx)
	if err != nil {
		return nil, err
	}
	switch cmd.Mode {
	case handoff.StoreCreate:
		if head == nil || head.Record != nil {
			return nil, Refused
		}
		if err := s.journal.Create(ctx); err != nil {
			return nil, err
		}
		return &OpenResult{}, nil
	case handoff.StoreOpen:
		return s.succeed(ctx, head, cmd)
	}
	return nil, Refused
}

func (s Opening) succeed(ctx context.Context, head *handoff.Head, cmd OpenCommand) (*OpenResult, error) {
	if !cmd.PreviousHostDrainConfirmed || head == nil || head.Record == nil {
		return nil, Refused
	}
	attempt, err := s.newAttempt()
	if err != nil {
		return nil, err
	}
	next := journal.Scope{ProfileID: cmd.Binding.ProfileID, BackendGeneration: cmd.Binding.BackendGeneration}
	successor, err := Consume(ctx, s.service, head.Record.Publication, handoff.Consumption{PreviousHostDrainConfirmed: cmd.PreviousHostDrainConfirmed, Next: next, NextBinding: cmd.Binding, AttemptID: attempt})
	if err != nil {
		return nil, err
	}
	// Consume fences this exact attempt before journal/open/handshake. Any later
	// error retains that fence; no constructor fallback or replacement generation.
	if err := successor.Succeed(ctx, s.journal); err != nil {
		return nil, err
	}
	return &OpenResult{History: successor.History}, nil
}

// OpenJournal selects the one way a start opens its journal. A start that names
// a host lifetime and claimed no session takes part in the handoff. A fresh
// session, and a legacy or test launch without an exact host lifetime, create
// only the strict journal and receive no retirement or successor capability.
// A failure is never answered by the other way.
func OpenJournal(ctx context.Context, fresh bool, hostLifetimeID string, strict, throughHandoff func(context.Context) error) error {
	if !fresh && hostLifetimeID != "" {
		return throughHandoff(ctx)
	}
	return strict(ctx)
}
