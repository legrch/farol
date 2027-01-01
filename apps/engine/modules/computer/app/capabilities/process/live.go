package process

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// live is one command from its start to the capture of its end.
type live struct {
	lease                                                  capability.Execution
	background                                             capability.Execution
	prepared                                               client.Prepared
	connector                                              process.ConnectorScope
	reservations                                           repo.ProcessReservation
	gate                                                   gate.Gate
	clock                                                  clock.Clock
	intent                                                 process.Intent
	pending, started, uncertain, terminal, cancelAttempted bool
	handle                                                 string
	child                                                  client.Child
	refusal                                                error
	cancellation                                           *client.CancelReceipt
	cancelFailure                                          error
	completionAttempted, completionPending, completed      bool
	completionOwner                                        *ownedSelection
	completionFailure                                      error
	// recorded: the journal held the operation before this engine reserved it,
	// so the engine never had a child.
	recorded bool
}

var _ capability.Process = (*live)(nil)

// Only a handed-off child may outlive its starting slot. All checks up to
// Spawn, and every response disclosure, still require that slot.
func (s *live) current(ctx context.Context) error {
	s.gate.Lock()
	lease := s.lease
	if s.started && s.background != nil {
		lease = s.background
	}
	s.gate.Unlock()
	return s.check(ctx, lease, nil)
}

func (s *live) withCurrent(ctx context.Context, disclose func() error) error {
	return s.check(ctx, s.lease, disclose)
}

func (s *live) check(ctx context.Context, lease capability.Execution, disclose func() error) error {
	if ctx == nil || ctx.Err() != nil {
		return fail("PROCESS_CANCELLED", false)
	}
	calls := 0
	var inspected error
	err := lease.WithSnapshot(ctx, s.intent.Binding.ParticipantID, func(snapshot authority.Snapshot) error {
		calls++
		if calls != 1 {
			inspected = fail("PROCESS_ADMISSION_UNAVAILABLE", false)
			return inspected
		}
		if snapshot.Participant == nil || snapshot.Approval == nil {
			inspected = fail("PROCESS_ADMISSION_UNAVAILABLE", false)
			return inspected
		}
		now := s.clock.Now()
		if now.UnixMilli() <= 0 || now.UnixMilli() > 9007199254740991 || !now.Before(s.intent.Deadline) {
			inspected = authority.Fail("AUTHORITY_EXPIRED", "task-grant")
			return inspected
		}
		p, a := *snapshot.Participant, *snapshot.Approval
		if p.ParticipantID != s.intent.Binding.ParticipantID {
			inspected = authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
			return inspected
		}
		full := s.intent.Seal.Full
		if full != (p.Grant.Commands == authority.FullCommands) || full && (p.Grant.Network != authority.ApprovedNetwork || a.Network != authority.ApprovedNetwork) {
			inspected = fail("PROCESS_UNAVAILABLE", false)
			return inspected
		}
		action := authority.Action{Identity: s.intent.Binding.Identity, Operation: authority.Operation{Kind: authority.Shell, WorkspaceID: s.intent.Seal.WorkspaceID, Path: s.intent.Seal.Cwd, Write: s.intent.Seal.Write}}
		inspected = authority.AuthorizeComputer(p, a, action, now)
		if inspected != nil {
			return inspected
		}
		// Path-bound approval: join by workspace ID and path. The seal's root
		// identity is the live preparation witness, verified natively.
		if !full {
			workspace, ok := authority.FindApproved(a, s.intent.Seal.WorkspaceID)
			if !ok || workspace.Root != s.intent.Seal.Root || !workspace.ShellVerified {
				inspected = authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
				return inspected
			}
		}
		s.gate.Lock()
		prepared := s.prepared
		s.gate.Unlock()
		if prepared != nil && !prepared.MatchesPolicy(snapshot) {
			inspected = authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
			return inspected
		}
		if ctx.Err() != nil {
			inspected = fail("PROCESS_CANCELLED", false)
			return inspected
		}
		if disclose != nil {
			inspected = disclose()
		}
		return inspected
	})
	if err != nil {
		var known *domain.AuthorityFailure
		var local *domain.ProcessFailure
		if errors.As(err, &known) || errors.As(err, &local) {
			return err
		}
		return fail("PROCESS_ADMISSION_UNAVAILABLE", false)
	}
	if calls != 1 {
		return fail("PROCESS_ADMISSION_UNAVAILABLE", false)
	}
	return inspected
}

// Handle is the child's handle, empty until it started.
func (s *live) Handle() string {
	s.gate.Lock()
	defer s.gate.Unlock()
	return s.handle
}

// Started reports that the child was handed off.
func (s *live) Started() bool {
	s.gate.Lock()
	defer s.gate.Unlock()
	return s.started
}

// Recorded reports that the journal held the operation before this command
// reserved it.
func (s *live) Recorded() bool {
	s.gate.Lock()
	defer s.gate.Unlock()
	return s.recorded
}
