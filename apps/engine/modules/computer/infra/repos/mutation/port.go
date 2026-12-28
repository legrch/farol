package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

// Inspector adapts the closed mutation inspections to the Computer application
// port. It is stateless: locks, pins, synchronous visitors, final rechecks and
// every error stay exactly those of the wrapped functions. A nil visitor stays
// nil so each function keeps its own refusal for it. Returned observations are
// discarded; visitors receive the only copies.
type Inspector struct{}

var _ repo.ClosedMutationInspector = Inspector{}

func (Inspector) InspectSettled(ctx context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.SettledRecord, visit func(inspection.SettledInspection) error) error {
	_, err := InspectSettled(ctx, repoRoot(root), repoSelection(selection), settledRecords(expected), settledVisitor(visit))
	return err
}

func (Inspector) InspectInterrupted(ctx context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.SettledRecord, visit func(inspection.InterruptedInspection) error) error {
	_, err := InspectInterruptedChatSettled(ctx, repoRoot(root), repoSelection(selection), settledRecords(expected), interruptedVisitor(visit))
	return err
}

func (Inspector) InspectPreserved(ctx context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.PreservedRecord, visit func(inspection.PreservedInspection) error) error {
	_, err := InspectPreserved(ctx, repoRoot(root), repoSelection(selection), preservedRecords(expected), preservedVisitor(visit))
	return err
}

func (Inspector) InspectPreservedAfterRestart(ctx context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.PreservedRecord, beforeBootSession string, visit func(inspection.PreservedInspection) error) error {
	_, err := InspectPreservedAfterMachineRestart(ctx, repoRoot(root), repoSelection(selection), preservedRecords(expected), beforeBootSession, preservedVisitor(visit))
	return err
}

func (Inspector) InspectClosedEmpty(ctx context.Context, root inspection.MutationRoot, visit func(inspection.EmptyInspection) error) error {
	var visitor func(EmptyInspection) error
	if visit != nil {
		visitor = func(v EmptyInspection) error { return visit(portEmpty(v)) }
	}
	return WithClosedEmptyInspection(ctx, repoRoot(root), visitor)
}

func (Inspector) InspectOwner(ctx context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.OwnerRecord, visit func(inspection.OwnerInspection) error) error {
	_, err := InspectOwnerCompleted(ctx, repoRoot(root), ownerSelection(selection), ownerRecords(expected), ownerVisitor(visit))
	return err
}

func (Inspector) InspectEmpty(ctx context.Context, root inspection.MutationRoot) (*inspection.EmptyInspection, error) {
	v, err := InspectEmpty(ctx, repoRoot(root))
	if err != nil || v == nil {
		return nil, err
	}
	out := portEmpty(*v)
	return &out, nil
}

func repoRoot(r inspection.MutationRoot) Root {
	return Root{Path: r.Path, Device: r.Device, Inode: r.Inode, OwnerUID: r.OwnerUID}
}

func portRoot(r Root) inspection.MutationRoot {
	return inspection.MutationRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, OwnerUID: r.OwnerUID}
}

func repoSelection(s inspection.MutationSelection) SettledSelection {
	return SettledSelection{OwnerID: s.OwnerID, ProfileID: s.ProfileID, ComputerID: s.ComputerID}
}

func portRetained(r SettledRetainedRecord) inspection.RetainedRecord {
	return inspection.RetainedRecord{Key: r.Key, SHA256: r.SHA256, Identity: r.Identity}
}

func portEmpty(v EmptyInspection) inspection.EmptyInspection {
	return inspection.EmptyInspection{Root: portRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
}

// A nil selection stays nil so each inspection keeps its own empty-set refusal.
func settledRecords(expected []inspection.SettledRecord) []ExpectedSettledRecord {
	if expected == nil {
		return nil
	}
	out := make([]ExpectedSettledRecord, len(expected))
	for i, r := range expected {
		out[i] = ExpectedSettledRecord{Key: r.Key, SHA256: r.SHA256, Binding: r.Binding}
	}
	return out
}

func preservedRecords(expected []inspection.PreservedRecord) []ExpectedPreservedRecord {
	if expected == nil {
		return nil
	}
	out := make([]ExpectedPreservedRecord, len(expected))
	for i, r := range expected {
		out[i] = ExpectedPreservedRecord{Key: r.Key, SHA256: r.SHA256, OutputParent: r.OutputParent, Identity: r.Identity}
	}
	return out
}

func ownerSelection(s inspection.MutationSelection) OwnerSelection {
	return OwnerSelection{OwnerID: s.OwnerID, ProfileID: s.ProfileID, ComputerID: s.ComputerID}
}

func ownerRecords(expected []inspection.OwnerRecord) []ExpectedOwnerRecord {
	if expected == nil {
		return nil
	}
	out := make([]ExpectedOwnerRecord, len(expected))
	for i, r := range expected {
		out[i] = ExpectedOwnerRecord{Key: r.Key, SHA256: r.SHA256, Binding: r.Binding}
	}
	return out
}

func settledVisitor(visit func(inspection.SettledInspection) error) func(SettledInspection) error {
	if visit == nil {
		return nil
	}
	return func(v SettledInspection) error {
		out := inspection.SettledInspection{Root: portRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
		for i, r := range v.Retained {
			out.Retained[i] = portRetained(r)
		}
		return visit(out)
	}
}

func interruptedVisitor(visit func(inspection.InterruptedInspection) error) func(InterruptedChatSettledInspection) error {
	if visit == nil {
		return nil
	}
	return func(v InterruptedChatSettledInspection) error {
		out := inspection.InterruptedInspection{Root: portRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
		for i, r := range v.Retained {
			out.Retained[i] = portRetained(r)
		}
		return visit(out)
	}
}

func ownerVisitor(visit func(inspection.OwnerInspection) error) func(OwnerInspection) error {
	if visit == nil {
		return nil
	}
	return func(v OwnerInspection) error {
		out := inspection.OwnerInspection{Root: portRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode}
		if v.Retained != nil {
			out.Retained = make([]inspection.RetainedRecord, len(v.Retained))
			for i, r := range v.Retained {
				out.Retained[i] = inspection.RetainedRecord{Key: r.Key, SHA256: r.SHA256, Identity: r.Identity}
			}
		}
		return visit(out)
	}
}

func preservedVisitor(visit func(inspection.PreservedInspection) error) func(PreservedInspection) error {
	if visit == nil {
		return nil
	}
	return func(v PreservedInspection) error {
		out := inspection.PreservedInspection{Root: portRoot(v.Root), MutationsDevice: v.MutationsDevice, MutationsInode: v.MutationsInode, LockDevice: v.LockDevice, LockInode: v.LockInode, ReservedProcesses: v.ReservedProcesses}
		if v.Retained != nil {
			out.Retained = make([]inspection.RetainedRecord, len(v.Retained))
			for i, r := range v.Retained {
				out.Retained[i] = portRetained(r)
			}
		}
		return visit(out)
	}
}
