package custody

import (
	"context"
	"time"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// The proof of a check is looked for at once and then every confirmPause, for at
// most confirmWait in all.
const (
	confirmWait  = 45 * time.Second
	confirmPause = time.Second
)

// ConfirmCommand ends a check whose one Send was claimed over Scope.
type ConfirmCommand struct{ Scope connector.AppScope }

// ConfirmResult is done, with the evidence, or unknown: something may have been
// sent, so it is never refused.
type ConfirmResult AttachResult

// Confirm waits for the proof of exactly that check and records it as Attach
// does. It sends nothing and grants no Send. The wait holds no turn and no slot.
// Settings that moved, or a caller that left, end it with nothing recorded; once
// the record began it is finished.
func (s *Service) Confirm(ctx context.Context, command ConfirmCommand) (*ConfirmResult, error) {
	scope := command.Scope
	// A scope that names no app would let the check of another one through.
	if scope.AppName == "" || !s.awaited(ctx, scope) {
		return s.unconfirmed(ctx), nil
	}
	release, free := s.checking(false)
	if !free {
		return s.unconfirmed(ctx), nil
	}
	defer release()
	if !s.turn.enter(ctx) {
		return s.unconfirmed(ctx), nil
	}
	defer s.turn.unlock()
	outcome, evidence := s.attach(context.WithoutCancel(ctx), AttachCommand{Wanted: &connector.Wanted{WorkspaceID: scope.WorkspaceID}, Scope: &scope})
	if outcome.Status == Refused {
		outcome.Status, outcome.Code = Unknown, codeUnsettled
	}
	return &ConfirmResult{Outcome: outcome, Evidence: evidence}, nil
}

func (s *Service) unconfirmed(ctx context.Context) *ConfirmResult {
	return &ConfirmResult{Outcome: s.unknown(ctx, codeUnsettled)}
}

// awaited waits for the proof of scope and reports whether a record is to be
// judged. It is also where none came in time or it could not be read: the
// attachment may stand already.
func (s *Service) awaited(ctx context.Context, scope connector.AppScope) bool {
	waiting, done := s.within(ctx, confirmWait)
	defer done()
	for {
		if !s.stands(ctx, scope) {
			return false
		}
		proof, err := s.deps.Proofs.Proof(waiting)
		switch {
		case ctx.Err() != nil:
			return false
		case err != nil,
			proof != nil && proof.ChallengeSHA256 == scope.ChallengeSHA256 && equal(proof.WorkspaceID, scope.WorkspaceID):
			return true
		}
		due, stop := s.deps.Timers.Timer(confirmPause)
		select {
		case <-due:
		case <-waiting.Done():
			stop()
			return ctx.Err() == nil
		}
	}
}

// stands reports that the settings still are what scope says.
func (s *Service) stands(ctx context.Context, scope connector.AppScope) bool {
	current := s.deps.Records.Current(ctx)
	if current == nil {
		return false
	}
	record, err := settings.Held(current)
	return err == nil && scope.Current(record)
}

// within is ctx that also ends once bound has passed.
func (s *Service) within(ctx context.Context, bound time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	due, stop := s.deps.Timers.Timer(bound)
	go func() {
		defer stop()
		select {
		case <-due:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}
