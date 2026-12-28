package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// Disclosure runs fn under the current read lease of the mutation of an
// identity in a workspace at a path, and refuses when that lease does not
// cover it.
type Disclosure func(context.Context, mutation.Identity, string, string, func() error) error

// HistoryAccess is how a self-test observation reads: Confirm rechecks the
// connector slot as it is now, Guard admits one read lease on it, Owner
// names whose records are read, and Invalid and Unavailable are the
// boundary's refusals.
type HistoryAccess struct {
	Owner                Owner
	Confirm              func(context.Context) error
	Guard                func(context.Context) (Disclosure, error)
	Invalid, Unavailable func() error
}

func (a HistoryAccess) ready() bool {
	return a.Confirm != nil && a.Guard != nil && a.Invalid != nil && a.Unavailable != nil
}

// owns reports b a binding of a's owner.
func (a HistoryAccess) owns(b mutation.SelfTestBinding) bool {
	return b.Identity.OwnerID == a.Owner.OwnerID && b.Identity.ProfileID == a.Owner.ProfileID && b.Identity.ComputerID == a.Owner.ComputerID
}

// probeID is the operation ID of the fixed probe each listing checks its
// workspace with before and after reading.
const probeID = "00000000-0000-4000-8000-000000000000"

// writeChild is the identity of b's fixture write, the child whose read
// lease discloses b.
func writeChild(b mutation.SelfTestBinding) mutation.Identity {
	suffix := "-st1-write"
	if b.Version == 4 {
		suffix = "-st4-write"
	} else if b.Version == 3 {
		suffix = "-st3-write"
	} else if b.Version == 2 {
		suffix = "-st2-write"
	}
	return mutation.Identity{Scope: mutation.ScopeConnector, OperationID: b.Identity.OperationID + suffix, OwnerID: b.Identity.OwnerID, ProfileID: b.Identity.ProfileID, ComputerID: b.Identity.ComputerID}
}

// checkPath is the fixture file of b's scratch.
func checkPath(b mutation.SelfTestBinding) string {
	return mutation.ScratchPath(b.Identity.OperationID) + "/check.txt"
}

// ListMarkersQuery lists the selection markers of Workspace from Repository.
type ListMarkersQuery struct {
	Workspace  string
	Repository repo.SelfTestMarkerHistoryRepository
	Access     HistoryAccess
}

// ListMarkersResult is the workspace's markers, in repository order.
type ListMarkersResult struct {
	Entries []selftest.MarkerHistoryEntry
}

// ListMarkers is observation only. Marker history is scoped and rechecked
// under the current read lease before any original operation identity is
// exposed; a refused or incomplete inventory is never an empty one.
func (v *Service) ListMarkers(ctx context.Context, q ListMarkersQuery) (*ListMarkersResult, error) {
	a := q.Access
	if !a.ready() {
		return nil, ErrUnavailable
	}
	if !mutation.Identifier(q.Workspace, 120) {
		return nil, a.Invalid()
	}
	if err := a.Confirm(ctx); err != nil {
		return nil, err
	}
	if q.Repository == nil {
		return nil, a.Unavailable()
	}
	guard, err := a.Guard(ctx)
	if err != nil {
		return nil, err
	}
	check := func(b mutation.SelfTestBinding) error {
		return guard(ctx, writeChild(b), q.Workspace, checkPath(b), func() error { return nil })
	}
	probe := mutation.SelfTestBinding{Identity: a.Owner.identity(mutation.ScopeOwnerSettings, probeID), WorkspaceID: q.Workspace, Version: 2}
	if err := check(probe); err != nil {
		return nil, err
	}
	entries, err := q.Repository.ListSelfTestMarkers(ctx, a.Owner.OwnerID, a.Owner.ProfileID, a.Owner.ComputerID)
	if err != nil {
		return nil, err
	}
	out := make([]selftest.MarkerHistoryEntry, 0)
	for _, entry := range entries {
		b := entry.Binding
		if !b.Valid() || !a.owns(b) {
			return nil, a.Unavailable()
		}
		switch entry.Phase {
		case mutation.SelfTestMarkerSelected, mutation.SelfTestMarkerSettling, mutation.SelfTestMarkerSettled:
		default:
			return nil, a.Unavailable()
		}
		if b.WorkspaceID != q.Workspace {
			continue
		}
		if err := check(b); err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	if err := check(probe); err != nil {
		return nil, err
	}
	if err := a.Confirm(ctx); err != nil {
		return nil, err
	}
	return &ListMarkersResult{Entries: out}, nil
}

// ListHistoryQuery lists the self-tests of Workspace from Repository.
type ListHistoryQuery struct {
	Workspace  string
	Repository repo.SelfTestHistoryRepository
	Access     HistoryAccess
}

// ListHistoryResult is the workspace's self-tests, in repository order.
type ListHistoryResult struct{ Entries []selftest.HistoryEntry }

// ListHistory discovers original identities without renewing them. Every
// returned item is qualified against the current workspace read lease; a
// refused or incomplete inventory is never an empty one.
func (v *Service) ListHistory(ctx context.Context, q ListHistoryQuery) (*ListHistoryResult, error) {
	a := q.Access
	if !a.ready() {
		return nil, ErrUnavailable
	}
	if !mutation.Identifier(q.Workspace, 120) {
		return nil, a.Invalid()
	}
	if err := a.Confirm(ctx); err != nil {
		return nil, err
	}
	if q.Repository == nil {
		return nil, a.Unavailable()
	}
	guard, err := a.Guard(ctx)
	if err != nil {
		return nil, err
	}
	probe := a.Owner.identity(mutation.ScopeConnector, probeID+"-st2-write")
	checkWorkspace := func() error {
		return guard(ctx, probe, q.Workspace, mutation.ScratchPath(probeID)+"/check.txt", func() error { return nil })
	}
	if err := checkWorkspace(); err != nil {
		return nil, err
	}
	entries, err := q.Repository.ListSelfTests(ctx, a.Owner.OwnerID, a.Owner.ProfileID, a.Owner.ComputerID)
	if err != nil {
		return nil, err
	}
	out := make([]selftest.HistoryEntry, 0)
	for _, entry := range entries {
		b := entry.Binding
		if !b.Valid() || !a.owns(b) {
			return nil, a.Unavailable()
		}
		switch entry.Phase {
		case mutation.Prepared, mutation.Completed, mutation.Failed, mutation.OutcomeUnknown:
		default:
			return nil, a.Unavailable()
		}
		if b.WorkspaceID != q.Workspace {
			continue
		}
		if err := guard(ctx, writeChild(b), q.Workspace, checkPath(b), func() error { return nil }); err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	if err := checkWorkspace(); err != nil {
		return nil, err
	}
	if err := a.Confirm(ctx); err != nil {
		return nil, err
	}
	return &ListHistoryResult{Entries: out}, nil
}

// ObserveParentQuery observes the original parent of Binding in Repository.
type ObserveParentQuery struct {
	Binding    mutation.SelfTestBinding
	Repository repo.SelfTestRepository
	Access     HistoryAccess
}

// ObserveParentResult is the parent's report: unknown unless disclosed.
type ObserveParentResult struct{ Report selftest.Report }

// ObserveParent reads only the original parent. It cannot create, restore,
// resume or repeat a child; missing and Prepared are unknown. The current
// read lease is checked before and after repository IO. The result carries
// the unknown report beside an error.
func (v *Service) ObserveParent(ctx context.Context, q ObserveParentQuery) (*ObserveParentResult, error) {
	unknown := &ObserveParentResult{Report: selftest.Report{Status: "unknown"}}
	a, binding := q.Access, q.Binding
	if !a.ready() {
		return unknown, ErrUnavailable
	}
	if !binding.Valid() || !a.owns(binding) {
		return unknown, a.Invalid()
	}
	if err := a.Confirm(ctx); err != nil {
		return unknown, err
	}
	if q.Repository == nil {
		return unknown, a.Unavailable()
	}
	guard, err := a.Guard(ctx)
	if err != nil {
		return unknown, err
	}
	child, path := writeChild(binding), checkPath(binding)
	if err := guard(ctx, child, binding.WorkspaceID, path, func() error { return nil }); err != nil {
		return unknown, err
	}
	record, err := q.Repository.LoadSelfTest(ctx, binding)
	if err != nil {
		return unknown, err
	}
	var disclosed selftest.Report
	err = guard(ctx, child, binding.WorkspaceID, path, func() error {
		if record == nil {
			disclosed = unknown.Report
			return nil
		}
		if record.Binding() != binding {
			return a.Unavailable()
		}
		disclosed = selftest.ReportOf(record)
		return nil
	})
	if err != nil {
		return unknown, err
	}
	return &ObserveParentResult{Report: disclosed}, nil
}
