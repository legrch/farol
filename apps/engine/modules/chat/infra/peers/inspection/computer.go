// Package inspection adapts Computer's published closed inspections to Chat's
// ComputerInspection port. It maps values only: every visitor stays the
// caller's synchronous callback, runs while Computer holds its lock and pins,
// and every error, including a visitor's, is returned unchanged.
package inspection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	computer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/inspection"
)

// contract is the published Computer surface this peer uses. Tests supply a
// labelled double; production passes the actual *computer.Contract.
type contract interface {
	InspectAccess(context.Context, computer.InspectAccessRequest) (*computer.InspectAccessResponse, error)
	InspectSettled(context.Context, computer.InspectSettledRequest) (*computer.InspectSettledResponse, error)
	InspectInterrupted(context.Context, computer.InspectInterruptedRequest) (*computer.InspectInterruptedResponse, error)
	InspectPreserved(context.Context, computer.InspectPreservedRequest) (*computer.InspectPreservedResponse, error)
	InspectClosedEmpty(context.Context, computer.InspectClosedEmptyRequest) (*computer.InspectClosedEmptyResponse, error)
	InspectOwner(context.Context, computer.InspectOwnerRequest) (*computer.InspectOwnerResponse, error)
	InspectEmpty(context.Context, computer.InspectEmptyRequest) (*computer.InspectEmptyResponse, error)
}

type Peer struct{ computer contract }

var _ peer.ComputerInspection = (*Peer)(nil)

func New(owner *computer.Contract) *Peer { return &Peer{computer: owner} }

func (p *Peer) InspectAccess(ctx context.Context, root string, binding recovery.ComputerAccessBinding, expected [32]byte, visit func(recovery.ComputerAccessInspection) error) error {
	var visitor func(computer.AccessInspection) error
	if visit != nil {
		visitor = func(v computer.AccessInspection) error {
			return visit(recovery.ComputerAccessInspection{Binding: recovery.ComputerAccessBinding{ProfileID: v.Binding.ProfileID, OwnerID: v.Binding.OwnerID, ComputerID: v.Binding.ComputerID}, Digest: v.Digest, Status: recovery.ComputerAccessStatus{Revision: v.Status.Revision, Generation: v.Status.Generation, ApprovalPresent: v.Status.ApprovalPresent}})
		}
	}
	_, err := p.computer.InspectAccess(ctx, computer.InspectAccessRequest{Root: root, Binding: computer.AccessBinding{ProfileID: binding.ProfileID, OwnerID: binding.OwnerID, ComputerID: binding.ComputerID}, Expected: expected, Visit: visitor})
	return err
}

func (p *Peer) InspectSettled(ctx context.Context, root recovery.ComputerRoot, selection peer.ComputerSelection, expected []recovery.ComputerSettledRecord, visit func(recovery.ComputerSettledInspection) error) error {
	var visitor func(computer.SettledInspection) error
	if visit != nil {
		visitor = func(v computer.SettledInspection) error {
			out := recovery.ComputerSettledInspection{Root: chatRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
			for i, r := range v.Retained {
				out.Retained[i] = chatRetained(r)
			}
			return visit(out)
		}
	}
	_, err := p.computer.InspectSettled(ctx, computer.InspectSettledRequest{Root: computerRoot(root), Selection: computerSelection(selection), Expected: settledRecords(expected), Visit: visitor})
	return err
}

func (p *Peer) InspectInterrupted(ctx context.Context, root recovery.ComputerRoot, selection peer.ComputerSelection, expected []recovery.ComputerSettledRecord, visit func(recovery.ComputerInterruptedInspection) error) error {
	var visitor func(computer.InterruptedInspection) error
	if visit != nil {
		visitor = func(v computer.InterruptedInspection) error {
			out := recovery.ComputerInterruptedInspection{Root: chatRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
			for i, r := range v.Retained {
				out.Retained[i] = chatRetained(r)
			}
			return visit(out)
		}
	}
	_, err := p.computer.InspectInterrupted(ctx, computer.InspectInterruptedRequest{Root: computerRoot(root), Selection: computerSelection(selection), Expected: settledRecords(expected), Visit: visitor})
	return err
}

func (p *Peer) InspectPreserved(ctx context.Context, root recovery.ComputerRoot, selection peer.ComputerSelection, expected []recovery.ComputerPreservedRecord, beforeBootSession string, visit func(recovery.ComputerPreservedInspection) error) error {
	var visitor func(computer.PreservedInspection) error
	if visit != nil {
		visitor = func(v computer.PreservedInspection) error {
			return visit(recovery.ComputerPreservedInspection{Root: chatRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode, Retained: chatRetainedList(v.Retained), ReservedProcesses: v.ReservedProcesses})
		}
	}
	var records []computer.PreservedRecord
	if expected != nil {
		records = make([]computer.PreservedRecord, len(expected))
		for i, r := range expected {
			records[i] = computer.PreservedRecord{Key: r.Key, SHA256: r.SHA256, OutputParent: r.OutputParent, Identity: computerIdentity(r.Identity)}
		}
	}
	_, err := p.computer.InspectPreserved(ctx, computer.InspectPreservedRequest{Root: computerRoot(root), Selection: computerSelection(selection), Expected: records, BeforeBootSession: beforeBootSession, Visit: visitor})
	return err
}

func (p *Peer) InspectClosedEmpty(ctx context.Context, root recovery.ComputerRoot, visit func(recovery.ComputerEmptyInspection) error) error {
	var visitor func(computer.EmptyInspection) error
	if visit != nil {
		visitor = func(v computer.EmptyInspection) error { return visit(chatEmpty(v)) }
	}
	_, err := p.computer.InspectClosedEmpty(ctx, computer.InspectClosedEmptyRequest{Root: computerRoot(root), Visit: visitor})
	return err
}

func (p *Peer) InspectOwner(ctx context.Context, root recovery.ComputerRoot, selection peer.ComputerSelection, expected []recovery.ComputerOwnerRecord, visit func(recovery.ComputerOwnerInspection) error) error {
	var visitor func(computer.OwnerInspection) error
	if visit != nil {
		visitor = func(v computer.OwnerInspection) error {
			return visit(recovery.ComputerOwnerInspection{Root: chatRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode, Retained: chatRetainedList(v.Retained)})
		}
	}
	var records []computer.OwnerRecord
	if expected != nil {
		records = make([]computer.OwnerRecord, len(expected))
		for i, r := range expected {
			records[i] = computer.OwnerRecord{Key: r.Key, SHA256: r.SHA256, Binding: computerBinding(r.Binding)}
		}
	}
	_, err := p.computer.InspectOwner(ctx, computer.InspectOwnerRequest{Root: computerRoot(root), Selection: computerSelection(selection), Expected: records, Visit: visitor})
	return err
}

func (p *Peer) InspectEmpty(ctx context.Context, root recovery.ComputerRoot) (*recovery.ComputerEmptyInspection, error) {
	result, err := p.computer.InspectEmpty(ctx, computer.InspectEmptyRequest{Root: computerRoot(root)})
	if err != nil {
		return nil, err
	}
	out := chatEmpty(result.Inspection)
	return &out, nil
}

func computerRoot(r recovery.ComputerRoot) computer.Root {
	return computer.Root{Path: r.Path, Device: r.Device, Inode: r.Inode, OwnerUID: r.OwnerUID}
}

func chatRoot(r computer.Root) recovery.ComputerRoot {
	return recovery.ComputerRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, OwnerUID: r.OwnerUID}
}

func computerSelection(s peer.ComputerSelection) computer.Selection {
	return computer.Selection{OwnerID: s.OwnerID, ProfileID: s.ProfileID, ComputerID: s.ComputerID}
}

func computerIdentity(i recovery.ComputerMutationIdentity) computer.Identity {
	return computer.Identity{OperationID: i.OperationID, OwnerID: i.OwnerID, SessionID: i.SessionID, TaskID: i.TaskID, TaskEpoch: i.TaskEpoch, ParticipantID: i.ParticipantID, Scope: i.Scope, ProfileID: i.ProfileID, ComputerID: i.ComputerID}
}

func chatIdentity(i computer.Identity) recovery.ComputerMutationIdentity {
	return recovery.ComputerMutationIdentity{OperationID: i.OperationID, OwnerID: i.OwnerID, SessionID: i.SessionID, TaskID: i.TaskID, TaskEpoch: i.TaskEpoch, ParticipantID: i.ParticipantID, Scope: i.Scope, ProfileID: i.ProfileID, ComputerID: i.ComputerID}
}

func computerBinding(b recovery.ComputerMutationBinding) computer.Binding {
	c, s := b.Connector, b.Scratch
	return computer.Binding{Identity: computerIdentity(b.Identity), WorkspaceID: b.WorkspaceID, RequestDigest: b.RequestDigest, ComputerGeneration: b.ComputerGeneration, RelativePath: b.RelativePath,
		Connector: computer.ConnectorOrigin{BuildID: c.BuildID, BackendGeneration: c.BackendGeneration, RuntimeID: c.RuntimeID, ConnectorGeneration: c.ConnectorGeneration, SessionID: c.SessionID, TaskID: c.TaskID, ParticipantID: c.ParticipantID, TurnID: c.TurnID, CallID: c.CallID, TaskEpoch: c.TaskEpoch, Generation: c.Generation, Operation: c.Operation},
		Scratch:   computer.ScratchBinding{RunID: s.RunID, Root: s.Root, Leaf: s.Leaf, RootIdentity: computer.DirectoryIdentity{Device: s.RootIdentity.Device, Inode: s.RootIdentity.Inode}, ExpectedInventory: s.ExpectedInventory}}
}

// A nil selection stays nil so each store keeps its own empty-set refusal.
func settledRecords(expected []recovery.ComputerSettledRecord) []computer.SettledRecord {
	if expected == nil {
		return nil
	}
	out := make([]computer.SettledRecord, len(expected))
	for i, r := range expected {
		out[i] = computer.SettledRecord{Key: r.Key, SHA256: r.SHA256, Binding: computerBinding(r.Binding)}
	}
	return out
}

func chatRetained(r computer.RetainedRecord) recovery.ComputerRetainedRecord {
	return recovery.ComputerRetainedRecord{Key: r.Key, SHA256: r.SHA256, Identity: chatIdentity(r.Identity)}
}

func chatRetainedList(records []computer.RetainedRecord) []recovery.ComputerRetainedRecord {
	if records == nil {
		return nil
	}
	out := make([]recovery.ComputerRetainedRecord, len(records))
	for i, r := range records {
		out[i] = chatRetained(r)
	}
	return out
}

func chatEmpty(v computer.EmptyInspection) recovery.ComputerEmptyInspection {
	return recovery.ComputerEmptyInspection{Root: chatRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
}
