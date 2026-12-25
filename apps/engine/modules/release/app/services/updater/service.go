// Package updater owns the closed and live release updaters
// (`run-closed-release-helper` and `run-live-release-helper`): custody,
// pre-acknowledgement readiness, the one refused or ready frame, the single
// execution and its terminal outcome. Each run makes exactly one attempt; no
// outcome is retried, and an outcome-unknown step is never reported as a
// refusal.
package updater

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"time"
)

// Dependencies are the updaters' effects and the application owners they
// compose.
type Dependencies struct {
	Custody      client.UpdaterCustody
	Installation client.UpdaterInstallation
	Clock        client.UpdaterClock
	Gates        capability.UpdaterGates
	Protocols    capability.UpdaterProtocols
	Milestones   capability.UpdaterMilestones
	// Recovery is the policy owner of a live recover request alone.
	Recovery capability.HelperRecoveryPolicies
	Waits    capability.UpdaterWaits
}

// Service runs the release updaters.
type Service struct{ dependencies Dependencies }

// New returns the Service over its dependencies.
func New(dependencies Dependencies) *Service { return &Service{dependencies: dependencies} }

// ClosedCommand carries the process's original absolute bound, captured
// before any request work.
type ClosedCommand struct{ Until time.Time }

// ClosedResult is the closed run's terminal outcome.
type ClosedResult struct{ Outcome updaterdomain.Outcome }

// LiveCommand carries the process's original absolute bound, captured before
// any request work.
type LiveCommand struct{ Until time.Time }

// LiveResult is the live run's terminal outcome.
type LiveResult struct{ Outcome updaterdomain.Outcome }

// Closed makes the closed updater's one attempt. Every failure is folded into
// the outcome; the error is always nil.
func (s *Service) Closed(ctx context.Context, cmd ClosedCommand) (*ClosedResult, error) {
	return &ClosedResult{Outcome: closedEntry(ctx, cmd.Until, s.closed())}, nil
}

// Live makes the live updater's one attempt. Every failure is folded into the
// outcome; the error is always nil.
func (s *Service) Live(ctx context.Context, cmd LiveCommand) (*LiveResult, error) {
	return &LiveResult{Outcome: liveEntry(ctx, cmd.Until, s.live())}, nil
}

func (s *Service) shared() shared {
	d := s.dependencies
	return shared{bind: d.Protocols.Bind, milestone: d.Milestones.New, clock: d.Clock, gates: d.Gates}
}

func (s *Service) closed() closedDependencies {
	custody := s.dependencies.Custody
	return closedDependencies{
		take:      custody.TakeClosed,
		borrow:    func(l client.UpdaterLease, fn func() error) error { return l.Borrow(fn) },
		open:      custody.Open,
		admission: custody.AdmitClosed,
		ready:     s.ready,
		execute:   s.execute,
		shared:    s.shared(),
	}
}

func (s *Service) live() liveDependencies {
	d := s.dependencies
	return liveDependencies{
		take:      d.Custody.TakeLive,
		open:      d.Custody.Open,
		admission: d.Custody.AdmitLive,
		ready:     s.ready,
		execute:   s.execute,
		measure:   s.measure,
		reopen: func(ctx context.Context, config client.UpdaterConfig, build release.HelperBuild) error {
			return s.dependencies.Installation.Reopen(ctx, config, build)
		},
		now:      d.Clock.Now,
		recovery: d.Recovery,
		shared:   s.shared(),
	}
}

// measure observes this very process for a relaunch hint.
func (s *Service) measure(ctx context.Context, until time.Time) (release.HelperSelfIdentity, error) {
	pid, probe, err := s.dependencies.Custody.Self()
	if err != nil {
		return release.HelperSelfIdentity{}, err
	}
	return s.dependencies.Waits.Measure(ctx, until, pid, probe, s.dependencies.Clock)
}

// closedEntry composes the closed custody protocol, runs the one Execute in
// its callback and maps the OUTER error plus the callback's captured outcome
// through terminal.
//
// Two refusals settle as Refused. A clean post-continuation application
// refusal from execute is recorded and the callback returns nil, so the
// custody scope settles normally. A provably clean PRE-ACK refusal sends the
// one refused handoff frame inside the composition, as Python does, and comes
// back as *refused. Every other callback or composition failure becomes the
// outer error; any other non-nil outer error always governs and is unknown. A
// panic anywhere is unknown.
func closedEntry(ctx context.Context, until time.Time, deps closedDependencies) (outcome updaterdomain.Outcome) {
	operationID := ""
	defer func() {
		if p := recover(); p != nil {
			outcome = terminal(operationID, nil, panicOf(p))
		}
	}()
	// The operation ID is learned from the parsed, validated request as soon
	// as the pre-ACK readiness scope holds it, so a readiness refusal still
	// names it.
	ready := deps.ready
	deps.ready = func(c context.Context, m capability.UpdaterMilestone, h helper) (capability.UpdaterReadiness, error) {
		if h.state != nil {
			operationID = h.state.request.OperationID
		}
		if ready == nil {
			return nil, fail(true)
		}
		return ready(c, m, h)
	}
	var result *capability.UpdaterResult
	var executeErr error
	outer := withClosed(ctx, until, func(scope helper) error {
		if scope.state != nil {
			operationID = scope.state.request.OperationID
		}
		result, executeErr = scope.execute(ctx)
		if cleanRefusal(executeErr) {
			return nil
		}
		return executeErr
	}, deps)
	if outer != nil {
		return terminal(operationID, nil, outer)
	}
	return terminal(operationID, result, executeErr)
}

// liveEntry mirrors closedEntry exactly: the same Execute callback, the same
// clean-refusal rule, the same pre-ACK refused-frame path and the same
// terminal classification.
func liveEntry(ctx context.Context, until time.Time, deps liveDependencies) (outcome updaterdomain.Outcome) {
	operationID := ""
	defer func() {
		if p := recover(); p != nil {
			outcome = terminal(operationID, nil, panicOf(p))
		}
	}()
	ready := deps.ready
	deps.ready = func(c context.Context, m capability.UpdaterMilestone, h helper) (capability.UpdaterReadiness, error) {
		if h.state != nil {
			operationID = h.state.request.OperationID
		}
		if ready == nil {
			return nil, fail(true)
		}
		return ready(c, m, h)
	}
	var result *capability.UpdaterResult
	var executeErr error
	outer := withLive(ctx, until, func(scope helper) error {
		if scope.state != nil {
			operationID = scope.state.request.OperationID
		}
		result, executeErr = scope.execute(ctx)
		if cleanRefusal(executeErr) {
			return nil
		}
		return executeErr
	}, deps)
	if outer != nil {
		return terminal(operationID, nil, outer)
	}
	return terminal(operationID, result, executeErr)
}
