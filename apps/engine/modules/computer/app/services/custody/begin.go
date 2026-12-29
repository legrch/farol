package custody

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// BeginQuery asks whether a check may go on towards its one Send.
type BeginQuery struct {
	// Scope is what an earlier answer said the check is over; without one the
	// check is new.
	Scope *connector.AppScope
	// Separate is the second check that the owner asks for beside an earlier one
	// of unknown outcome.
	Separate *connector.SeparateScope
}

// BeginResult is what the check is over and the one text it may send. Both are
// empty where the status is not done.
type BeginResult struct {
	Outcome
	Scope  connector.AppScope
	Prompt string
}

// Begin reads and reserves nothing: done is no permission to send, which Claim
// alone gives. It is asked before anything is prepared and again after every
// wait of the desktop.
func (s *Service) Begin(ctx context.Context, query BeginQuery) (*BeginResult, error) {
	refused := func(code string) (*BeginResult, error) {
		return &BeginResult{Outcome: s.refused(ctx, code)}, nil
	}
	current := s.deps.Records.Current(ctx)
	if current == nil {
		return refused(codeUnavailable)
	}
	record, err := settings.Held(current)
	if err != nil {
		return refused(codeUnavailable)
	}
	// The app is chosen for one connector generation, so a scope that moved can
	// leave no app: a check that began says that it moved, not what is missing.
	if query.Scope != nil && !query.Scope.Claimable(record) {
		return refused(codeChanged)
	}
	if _, chosen := record.Connector.SelectedApp(); !chosen {
		return refused(codeTarget)
	}
	scope, claimable := connector.Beginning(record, s.deps.BuildID)
	if !claimable || !s.deps.Process.Running(ctx) {
		return refused(codeNotReady)
	}
	switch {
	case query.Separate != nil && !settings.Separately(current, *query.Separate, s.deps.BuildID),
		query.Scope != nil && !query.Scope.Same(scope):
		return refused(codeChanged)
	case query.Separate == nil && record.Connect.OutcomeUnknown:
		return refused(codeUnsettled)
	}
	attempted, err := s.deps.Claims.Claimed(scope.ChallengeSHA256)
	switch {
	case err != nil:
		return refused(codeUnreadable)
	case attempted:
		return refused(codeAttempted)
	}
	asked := check.Scope{Mode: check.Bootstrap, AppName: scope.AppName, Challenge: record.Connector.Challenge.Value}
	if scope.WorkspaceID != nil {
		asked.WorkspaceID = *scope.WorkspaceID
	}
	return &BeginResult{Outcome: s.done(ctx), Scope: scope, Prompt: check.Prompt(asked)}, nil
}
