package custody

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// AttemptedQuery asks whether a challenge is consumed.
type AttemptedQuery struct{ ChallengeSHA256 string }

// AttemptedResult is refused where the claims cannot be read.
type AttemptedResult struct {
	Outcome
	Attempted bool
}

// Attempted answers the existence question before anything is prepared.
func (s *Service) Attempted(ctx context.Context, query AttemptedQuery) (*AttemptedResult, error) {
	attempted, err := s.deps.Claims.Claimed(query.ChallengeSHA256)
	if err != nil {
		return &AttemptedResult{Outcome: s.refused(ctx, codeUnreadable)}, nil
	}
	return &AttemptedResult{Outcome: s.done(ctx), Attempted: attempted}, nil
}

// Separate is the second check the owner consented to, with the connector
// binding the consent was asked over.
type Separate struct {
	Scope   connector.SeparateScope
	Binding connector.Binding
}

// ClaimCommand claims the one Send of a challenge.
type ClaimCommand struct {
	Scope    connector.AppScope
	Separate *Separate
}

// ClaimResult grants the Send only where its status is done.
type ClaimResult struct{ Outcome }

// Claim consumes the challenge and then records the check as pending, both
// before anything may be sent. The claim comes first: a failed or partial claim
// cannot leave the settings saying that an unsent message has an unknown
// outcome.
func (s *Service) Claim(ctx context.Context, command ClaimCommand) (*ClaimResult, error) {
	// A start or a Stop under way is answered at once, not waited for: over
	// either the challenge would be spent for nothing.
	release, free := s.checking(true)
	if !free {
		return &ClaimResult{s.refused(ctx, codeTask)}, nil
	}
	defer release()
	s.turn.lock()
	defer s.turn.unlock()
	return &ClaimResult{s.claim(context.WithoutCancel(ctx), command)}, nil
}

func (s *Service) claim(ctx context.Context, command ClaimCommand) Outcome {
	scope := command.Scope
	current := s.deps.Records.Current(ctx)
	if current == nil {
		return s.refused(ctx, codeChanged)
	}
	record, err := settings.Held(current)
	if err != nil || scope.BuildID != s.deps.BuildID || !scope.Claimable(record) ||
		command.Separate != nil && !settings.Separately(current, command.Separate.Scope, s.deps.BuildID) {
		return s.refused(ctx, codeChanged)
	}
	if command.Separate == nil && record.Connect.OutcomeUnknown {
		return s.refused(ctx, codeUnsettled)
	}
	var separate *connector.SeparateClaim
	if asked := command.Separate; asked != nil {
		if !separated(*asked, scope.ChallengeSHA256) {
			return s.refused(ctx, codeSeparate)
		}
		separate = &connector.SeparateClaim{AttemptID: s.deps.NewID(), Expected: asked.Scope, Binding: asked.Binding}
	}
	if attempted, err := s.deps.Claims.Claimed(scope.ChallengeSHA256); err != nil {
		return s.refused(ctx, codeUnreadable)
	} else if attempted {
		return s.refused(ctx, codeAttempted)
	}
	err = s.deps.Claims.Claim(scope.ChallengeSHA256, connector.ClaimRecord(scope.ChallengeSHA256, s.deps.Now(), separate))
	switch {
	case errors.Is(err, repo.ClaimConsumed):
		return s.refused(ctx, codeAttempted)
	case errors.Is(err, repo.ClaimAbsent):
		return s.refused(ctx, codeUnreadable)
	case err != nil:
		return s.unknown(ctx, codeUnreadable)
	}
	// The claim is on disk: nothing from here on reads as refused.
	var beside *connector.SeparateScope
	if command.Separate != nil {
		beside = &command.Separate.Scope
	}
	if s.deps.Records.MarkPending(ctx, scope, beside).Status != capability.RecordDone {
		return s.unknown(ctx, codeUnreadable)
	}
	return s.done(ctx)
}

// separated reports a binding that is the one the scope was asked over.
func separated(asked Separate, challengeSHA256 string) bool {
	binding := asked.Binding
	return asked.Scope.Valid() && asked.Scope.ChallengeSHA256 == challengeSHA256 &&
		binding.BuildID == asked.Scope.BuildID &&
		binding.ConnectorGeneration == strconv.FormatUint(asked.Scope.ConnectorGeneration, 10) &&
		binding.ProfileID != "" && binding.BackendGeneration != "" && binding.RuntimeID != ""
}

// ClearCommand reports a route that positively stopped before sending.
type ClearCommand struct {
	Scope connector.AppScope
	// Separate leaves a pending mark that is not this attempt's: an earlier
	// check's, or any where this one marked nothing. It still answers whether
	// the settings moved.
	Separate bool
}

// ClearResult is unknown where the pending mark could not be withdrawn.
type ClearResult struct{ Outcome }

// Clear withdraws the pending mark of exactly that attempt.
func (s *Service) Clear(ctx context.Context, command ClearCommand) (*ClearResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	return &ClearResult{s.clear(context.WithoutCancel(ctx), command)}, nil
}

func (s *Service) clear(ctx context.Context, command ClearCommand) Outcome {
	scope := command.Scope
	current := s.deps.Records.Current(ctx)
	if current == nil {
		return s.refused(ctx, codeChanged)
	}
	record, err := settings.Held(current)
	if err != nil || !scope.Current(record) {
		return s.refused(ctx, codeChanged)
	}
	if command.Separate || !record.Connect.OutcomeUnknown {
		return s.done(ctx)
	}
	cleared := s.deps.Records.ClearPending(ctx, connector.PendingExpectation{
		TunnelID: scope.TunnelID, ConnectorGeneration: scope.ConnectorGeneration,
		ComputerGeneration: scope.ComputerGeneration, RuntimeGeneration: scope.RuntimeGeneration,
		ChallengeSHA256: scope.ChallengeSHA256, BuildID: scope.BuildID, WorkspaceID: scope.WorkspaceID,
	})
	if cleared.Status != capability.RecordDone {
		return s.unknown(ctx, codeUnsettled)
	}
	return s.done(ctx)
}
