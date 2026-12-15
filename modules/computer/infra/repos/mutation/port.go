package mutation

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
)

// Inspector adapts the closed mutation inspections to the Computer application
// port. It is stateless: locks, pins, synchronous visitors, final rechecks and
// every error stay exactly those of the wrapped functions. A nil visitor stays
// nil so each function keeps its own refusal for it. Returned observations are
// discarded; visitors receive the only copies.
type Inspector struct{}

var _ port.ClosedMutationInspector = Inspector{}

func (Inspector) InspectSettled(ctx context.Context, root port.ClosedMutationRoot, selection port.ClosedMutationSelection, expected []port.ClosedSettledRecord, visit func(port.ClosedSettledInspection) error) error {
	_, err := InspectSettled(ctx, repoRoot(root), repoSelection(selection), settledRecords(expected), settledVisitor(visit))
	return err
}

func (Inspector) InspectInterrupted(ctx context.Context, root port.ClosedMutationRoot, selection port.ClosedMutationSelection, expected []port.ClosedSettledRecord, visit func(port.ClosedInterruptedInspection) error) error {
	_, err := InspectInterruptedChatSettled(ctx, repoRoot(root), repoSelection(selection), settledRecords(expected), interruptedVisitor(visit))
	return err
}

func (Inspector) InspectPreserved(ctx context.Context, root port.ClosedMutationRoot, selection port.ClosedMutationSelection, expected []port.ClosedPreservedRecord, visit func(port.ClosedPreservedInspection) error) error {
	_, err := InspectPreserved(ctx, repoRoot(root), repoSelection(selection), preservedRecords(expected), preservedVisitor(visit))
	return err
}

func (Inspector) InspectPreservedAfterRestart(ctx context.Context, root port.ClosedMutationRoot, selection port.ClosedMutationSelection, expected []port.ClosedPreservedRecord, beforeBootSession string, visit func(port.ClosedPreservedInspection) error) error {
	_, err := InspectPreservedAfterMachineRestart(ctx, repoRoot(root), repoSelection(selection), preservedRecords(expected), beforeBootSession, preservedVisitor(visit))
	return err
}

func (Inspector) InspectClosedEmpty(ctx context.Context, root port.ClosedMutationRoot, visit func(port.ClosedEmptyInspection) error) error {
	var visitor func(EmptyInspection) error
	if visit != nil {
		visitor = func(v EmptyInspection) error { return visit(portEmpty(v)) }
	}
	return WithClosedEmptyInspection(ctx, repoRoot(root), visitor)
}

func (Inspector) InspectOwner(ctx context.Context, root port.ClosedMutationRoot, selection port.ClosedMutationSelection, expected []port.ClosedOwnerRecord, visit func(port.ClosedOwnerInspection) error) error {
	_, err := InspectOwnerCompleted(ctx, repoRoot(root), ownerSelection(selection), ownerRecords(expected), ownerVisitor(visit))
	return err
}

func (Inspector) InspectEmpty(ctx context.Context, root port.ClosedMutationRoot) (*port.ClosedEmptyInspection, error) {
	v, err := InspectEmpty(ctx, repoRoot(root))
	if err != nil || v == nil {
		return nil, err
	}
	out := portEmpty(*v)
	return &out, nil
}

func repoRoot(r port.ClosedMutationRoot) Root {
	return Root{Path: r.Path, Device: r.Device, Inode: r.Inode, OwnerUID: r.OwnerUID}
}

func portRoot(r Root) port.ClosedMutationRoot {
	return port.ClosedMutationRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, OwnerUID: r.OwnerUID}
}

func repoSelection(s port.ClosedMutationSelection) SettledSelection {
	return SettledSelection{OwnerID: s.OwnerID, ProfileID: s.ProfileID, ComputerID: s.ComputerID}
}

func portRetained(r SettledRetainedRecord) port.ClosedRetainedRecord {
	return port.ClosedRetainedRecord{Key: r.Key, SHA256: r.SHA256, Identity: r.Identity}
}

func portEmpty(v EmptyInspection) port.ClosedEmptyInspection {
	return port.ClosedEmptyInspection{Root: portRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
}

// A nil selection stays nil so each inspection keeps its own empty-set refusal.
func settledRecords(expected []port.ClosedSettledRecord) []ExpectedSettledRecord {
	if expected == nil {
		return nil
	}
	out := make([]ExpectedSettledRecord, len(expected))
	for i, r := range expected {
		out[i] = ExpectedSettledRecord{Key: r.Key, SHA256: r.SHA256, Binding: r.Binding}
	}
	return out
}

func preservedRecords(expected []port.ClosedPreservedRecord) []ExpectedPreservedRecord {
	if expected == nil {
		return nil
	}
	out := make([]ExpectedPreservedRecord, len(expected))
	for i, r := range expected {
		out[i] = ExpectedPreservedRecord{Key: r.Key, SHA256: r.SHA256, OutputParent: r.OutputParent, Identity: r.Identity}
	}
	return out
}

func ownerSelection(s port.ClosedMutationSelection) OwnerSelection {
	return OwnerSelection{OwnerID: s.OwnerID, ProfileID: s.ProfileID, ComputerID: s.ComputerID}
}

func ownerRecords(expected []port.ClosedOwnerRecord) []ExpectedOwnerRecord {
	if expected == nil {
		return nil
	}
	out := make([]ExpectedOwnerRecord, len(expected))
	for i, r := range expected {
		out[i] = ExpectedOwnerRecord{Key: r.Key, SHA256: r.SHA256, Binding: r.Binding}
	}
	return out
}

func settledVisitor(visit func(port.ClosedSettledInspection) error) func(SettledInspection) error {
	if visit == nil {
		return nil
	}
	return func(v SettledInspection) error {
		out := port.ClosedSettledInspection{Root: portRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
		for i, r := range v.Retained {
			out.Retained[i] = portRetained(r)
		}
		return visit(out)
	}
}

func interruptedVisitor(visit func(port.ClosedInterruptedInspection) error) func(InterruptedChatSettledInspection) error {
	if visit == nil {
		return nil
	}
	return func(v InterruptedChatSettledInspection) error {
		out := port.ClosedInterruptedInspection{Root: portRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
		for i, r := range v.Retained {
			out.Retained[i] = portRetained(r)
		}
		return visit(out)
	}
}

func ownerVisitor(visit func(port.ClosedOwnerInspection) error) func(OwnerInspection) error {
	if visit == nil {
		return nil
	}
	return func(v OwnerInspection) error {
		out := port.ClosedOwnerInspection{Root: portRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
		if v.Retained != nil {
			out.Retained = make([]port.ClosedRetainedRecord, len(v.Retained))
			for i, r := range v.Retained {
				out.Retained[i] = port.ClosedRetainedRecord{Key: r.Key, SHA256: r.SHA256, Identity: r.Identity}
			}
		}
		return visit(out)
	}
}

func preservedVisitor(visit func(port.ClosedPreservedInspection) error) func(PreservedInspection) error {
	if visit == nil {
		return nil
	}
	return func(v PreservedInspection) error {
		out := port.ClosedPreservedInspection{Root: portRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode, ReservedProcesses: v.ReservedProcesses}
		if v.Retained != nil {
			out.Retained = make([]port.ClosedRetainedRecord, len(v.Retained))
			for i, r := range v.Retained {
				out.Retained[i] = portRetained(r)
			}
		}
		return visit(out)
	}
}
