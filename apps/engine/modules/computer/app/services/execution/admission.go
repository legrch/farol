package execution

import (
	"context"
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func unavailable() error {
	return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
}

func cancelled(ctx context.Context) error {
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	return nil
}

func classified(err error) error {
	var f *authority.Failure
	if errors.As(err, &f) {
		return err
	}
	return unavailable()
}

// Computer qualifies native state before entering either inspect callback.
// The task projection is synchronous and performs no native IO on entry. Only
// one workspace-parent mkdir or final file publication callback may run native
// IO under the current owners. Shared activation must adopt this one access-before-task order.
func (s *Service) withCurrent(ctx context.Context, expected *authority.Binding, inspect func(authority.Binding, port.AccessSnapshot) error) error {
	if err := cancelled(ctx); err != nil {
		return err
	}
	snapshotCalls := 0
	var snapshotResult error
	err := s.access.WithSnapshot(ctx, s.ceiling.Participant.ParticipantID, func(snapshot port.AccessSnapshot) (callbackErr error) {
		defer func() { snapshotResult = callbackErr }()
		snapshotCalls++
		if snapshotCalls != 1 {
			return unavailable()
		}
		if err := cancelled(ctx); err != nil {
			return err
		}
		if snapshot.Participant == nil || snapshot.Participant.ParticipantID != s.ceiling.Participant.ParticipantID {
			return authority.Fail("COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store")
		}
		if !authority.SameParticipantCeiling(*snapshot.Participant, s.ceiling.Participant) {
			return authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
		}
		if snapshot.Approval == nil {
			return authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "computer-policy")
		}
		if !authority.SameApprovalPolicy(*snapshot.Approval, s.ceiling.Approval) {
			return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
		}
		calls := 0
		var taskResult error
		err := s.tasks.WithCurrent(ctx, func(binding *authority.Binding) (callbackErr error) {
			defer func() { taskResult = callbackErr }()
			calls++
			if calls != 1 {
				return unavailable()
			}
			if err := cancelled(ctx); err != nil {
				return err
			}
			if binding == nil || binding.TurnID == "" || binding.ParticipantID != s.ceiling.Participant.ParticipantID || binding.Identity != s.ceiling.Participant.Grant.Identity || expected != nil && *binding != *expected {
				return authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
			}
			return inspect(*binding, snapshot)
		})
		if err != nil {
			return classified(err)
		}
		if calls != 1 {
			return unavailable()
		}
		return taskResult
	})
	if err != nil {
		return classified(err)
	}
	if snapshotCalls != 1 {
		return unavailable()
	}
	return snapshotResult
}

// A full approval produces an empty participant when no writer is composed.
func folderless(a authority.Approval, p authority.Participant) bool {
	if p.Grant.Policy.NoAccess() && p.MutationOwnership == authority.NoOwnership {
		return a.NoAccess() || a.WithoutFolders()
	}
	return a.WithoutFolders() && p.Grant.Policy.WithoutFolders() && p.MutationOwnership == authority.TaskOwnership
}

func (s *Service) admit(ctx context.Context, kind authority.Capability, catalogue bool) (*Lease, error) {
	var out *Lease
	err := s.withCurrent(ctx, nil, func(binding authority.Binding, snapshot port.AccessSnapshot) error {
		p, a := snapshot.Participant.Clone(), snapshot.Approval.Clone()
		emptyCatalogue := catalogue && folderless(a, p)
		required := kind
		if kind == capability.FullObservation {
			if p.Grant.Commands != authority.FullCommands || a.Commands != authority.FullCommands {
				return authority.Fail("AUTHORITY_COMMAND_DENIED", "task-grant")
			}
			required = authority.Shell
		}
		if !emptyCatalogue && (!slices.Contains(p.Grant.Capabilities, required) || kind == authority.NetworkUse) {
			return authority.Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant")
		}
		now := s.clock.Now()
		g := p.Grant
		input := authority.Admission{Identity: g.Identity, AuthorityID: g.AuthorityID, ComputerID: g.ComputerID, ComputerGeneration: g.ComputerGeneration, Policy: g.Policy}
		outer, err := authority.Reissue(a, input, now, authority.TaskGrantLifetime)
		if err != nil {
			return err
		}
		// Derive validates current permission through the existing mechanism. Keep
		// the sealed inherited restrictions/provenance; change time alone.
		p.Grant.ExpiresAt = outer.ExpiresAt
		lifetime := authority.OrdinaryExecutionLifetime
		if kind == authority.Verify {
			lifetime = authority.VerificationExecutionLifetime
		} else if kind == authority.Shell && g.Commands == authority.FullCommands {
			lifetime = authority.FullExecutionLifetime
		} else if kind == authority.Shell && a.FilePolicy == authority.RootScopedFiles {
			lifetime = authority.ProcessExecutionLifetime
		}
		fixed, err := authority.Lease(p, a, now, lifetime)
		if err != nil {
			return err
		}
		if err := cancelled(ctx); err != nil {
			return err
		}
		out = &Lease{service: s, binding: binding, fixed: *fixed}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		return nil, unavailable()
	}
	return out, nil
}
