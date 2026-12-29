package workspace

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

type correlation struct {
	authority.Binding
	generation uint64
	callID     string
}

type discoverySeal struct {
	participant authority.Participant
	approval    authority.Approval
}

func (s *Service) withDiscovery(ctx context.Context, binding correlation, inspect func(*authority.Participant, *authority.Approval) error) error {
	if s.selected == nil {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	if binding.OwnerID != s.selected.OwnerID {
		return authority.Fail("AUTHORITY_OWNER_MISMATCH", "task-grant")
	}
	if binding.Binding != *s.selected {
		return authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	return s.withAuthority(ctx, caller{identity: binding.Identity, participantID: binding.ParticipantID}, func(p *authority.Participant, a *authority.Approval) error {
		now := s.clock.Now()
		if now.After(p.Grant.ExpiresAt) {
			return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
		}
		if a.OwnerID != p.Grant.OwnerID {
			return authority.Fail("AUTHORITY_OWNER_MISMATCH", "computer-policy")
		}
		if a.ComputerID != p.Grant.ComputerID || a.Generation != p.Grant.ComputerGeneration || !p.Grant.FilePolicy.Valid() || !a.FilePolicy.Valid() || p.Grant.FilePolicy != a.FilePolicy {
			return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
		}
		if now.After(a.ExpiresAt) {
			return authority.Fail("AUTHORITY_EXPIRED", "computer-policy")
		}
		return inspect(p, a)
	})
}

func (s *Service) captureDiscovery(ctx context.Context, binding correlation) (discoverySeal, error) {
	var seal discoverySeal
	err := s.withDiscovery(ctx, binding, func(p *authority.Participant, a *authority.Approval) error {
		seal = discoverySeal{participant: p.Clone(), approval: a.Clone()}
		return nil
	})
	return seal, err
}

func (s *Service) discloseDiscovery(ctx context.Context, binding correlation, seal discoverySeal, publish func()) error {
	return s.withDiscovery(ctx, binding, func(p *authority.Participant, a *authority.Approval) error {
		if !authority.SameParticipantCeiling(*p, seal.participant) {
			return authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
		}
		if !authority.SameApprovalPolicy(*a, seal.approval) {
			return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
		}
		if err := cancelled(ctx); err != nil {
			return err
		}
		publish()
		return nil
	})
}

func (b correlation) contextQuery(workspaceID, relativePath string) ContextQuery {
	return ContextQuery{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: b.generation, CallID: b.callID, WorkspaceID: workspaceID, RelativePath: relativePath}
}

func (b correlation) validContext(out *ContextResult, workspaceID, relativePath string) bool {
	return out != nil && out.OwnerID == b.OwnerID && out.SessionID == b.SessionID && out.TaskID == b.TaskID && out.TaskEpoch == b.TaskEpoch && out.ParticipantID == b.ParticipantID && out.TurnID == b.TurnID && out.Generation == b.generation && out.CallID == b.callID && out.WorkspaceID == workspaceID && out.RelativePath == relativePath && out.Scope == "subtree" && validContextBinding(store.DirectoryBinding{RelativePath: out.RelativePath, Root: out.Root, ApprovedRoot: port.Root{Path: out.ApprovedRoot.Path, Device: out.ApprovedRoot.Device, Inode: out.ApprovedRoot.Inode}})
}
