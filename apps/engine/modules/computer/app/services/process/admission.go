package process

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func identifier(v string) bool { return processdomain.Identifier(v) }

// Only a handed-off child may outlive its starting slot. All checks up to
// Spawn, and every response disclosure, still require that slot.
func (s *Service) current(ctx context.Context) error {
	s.gate.Lock()
	lease := s.lease
	if s.started && s.background != nil {
		lease = s.background
	}
	s.gate.Unlock()
	return s.check(ctx, lease, nil)
}

func (s *Service) withCurrent(ctx context.Context, disclose func() error) error {
	return s.check(ctx, s.lease, disclose)
}

func (s *Service) check(ctx context.Context, lease Execution, disclose func() error) error {
	if ctx == nil || ctx.Err() != nil {
		return fail("PROCESS_CANCELLED", false)
	}
	calls := 0
	var inspected error
	err := lease.WithSnapshot(ctx, s.intent.Binding.ParticipantID, func(snapshot port.AccessSnapshot) error {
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
		if s.invocation != nil && p.Grant.AuthorityID != s.invocation.AdmissionID {
			inspected = authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
			return inspected
		}
		full := s.intent.Seal.Full
		if full != (p.Grant.Commands == authority.FullCommands) || full && (s.connector == nil || p.Grant.Network != authority.ApprovedNetwork || a.Network != authority.ApprovedNetwork) {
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
		prepared, preparer := s.prepared, s.preparer
		s.gate.Unlock()
		// Either is absent before its step; one that is here is always asked.
		if prepared != nil && !prepared.MatchesPolicy(snapshot) || preparer != nil && !preparer.MatchesPolicy(snapshot) {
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
		var known *authority.Failure
		var local *processdomain.Failure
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

func boundary(err error) error {
	var native *processdomain.NativeFailure
	if errors.As(err, &native) && !native.Unknown {
		if native.FilesystemUnsupported {
			return fail("PROCESS_FILESYSTEM_UNSUPPORTED", false)
		}
		return &processdomain.Failure{Code: "PROCESS_NATIVE_REFUSED", NativeRefusalReason: processdomain.ParseNativeRefusalReason(string(native.Reason))}
	}
	return fail("PROCESS_OUTCOME_UNKNOWN", true)
}
