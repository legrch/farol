package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// Markers lists the workspace's markers under the slot's read lease.
func (c Connector) Markers(ctx context.Context, workspace string) ([]selftest.MarkerHistoryEntry, error) {
	if !c.joined() || !c.present() {
		return nil, c.invalid()
	}
	owner := c.scratch()
	return owner.Service.listMarkers(ctx, workspace, owner.Repository, c.access())
}

// History lists the workspace's durable parents under the slot's read lease.
func (c Connector) History(ctx context.Context, workspace string) ([]selftest.HistoryEntry, error) {
	if !c.joined() || !c.present() {
		return nil, c.invalid()
	}
	owner := c.scratch()
	return owner.Service.listHistory(ctx, workspace, owner.Repository, c.access())
}

// Observe reads the durable parent of binding under the slot's read lease.
func (c Connector) Observe(ctx context.Context, binding mutation.SelfTestBinding) (selftest.Report, error) {
	if !c.joined() || !c.present() {
		return selftest.Report{Status: "unknown"}, c.invalid()
	}
	owner := c.scratch()
	return owner.Service.observeParent(ctx, binding, owner.Repository, c.access())
}

// access is the observations' access over the slot: the slot as it is now,
// its read lease and the root's identity.
func (c Connector) access() historyAccess {
	return historyAccess{Owner: c.Identity(),
		Confirm: c.confirm,
		Guard: func(ctx context.Context) (disclosure, error) {
			observation, err := c.Files.Disclosure(ctx)
			if err != nil {
				return nil, err
			}
			return observation.WithMutationObservation, nil
		},
		Invalid: c.invalid, Unavailable: c.unavailable}
}

// disclosure runs fn under the current read lease of the mutation of an
// identity in a workspace at a path, and refuses when that lease does not
// cover it.
type disclosure func(context.Context, mutation.Identity, string, string, func() error) error

// historyAccess is how a self-test observation reads: Confirm rechecks the
// connector slot as it is now, Guard admits one read lease on it, Owner
// names whose records are read, and Invalid and Unavailable are the
// boundary's refusals.
type historyAccess struct {
	Owner                Owner
	Confirm              func(context.Context) error
	Guard                func(context.Context) (disclosure, error)
	Invalid, Unavailable func() error
}

func (a historyAccess) ready() bool {
	return a.Confirm != nil && a.Guard != nil && a.Invalid != nil && a.Unavailable != nil
}

// owns reports b a binding of a's owner.
func (a historyAccess) owns(b mutation.SelfTestBinding) bool {
	return b.Identity.OwnerID == a.Owner.OwnerID && b.Identity.ProfileID == a.Owner.ProfileID && b.Identity.ComputerID == a.Owner.ComputerID
}

// probeID is the operation ID of the fixed probe each listing checks its
// workspace with before and after reading.
const probeID = "00000000-0000-4000-8000-000000000000"

// listMarkers lists the selection markers of workspace from repository. It is
// observation only. Marker history is scoped and rechecked
// under the current read lease before any original operation identity is
// exposed; a refused or incomplete inventory is never an empty one.
func (v *Service) listMarkers(ctx context.Context, workspace string, repository repo.SelfTestMarkerHistoryRepository, a historyAccess) ([]selftest.MarkerHistoryEntry, error) {
	if !a.ready() {
		return nil, ErrUnavailable
	}
	if !mutation.Identifier(workspace, 120) {
		return nil, a.Invalid()
	}
	if err := a.Confirm(ctx); err != nil {
		return nil, err
	}
	if repository == nil {
		return nil, a.Unavailable()
	}
	guard, err := a.Guard(ctx)
	if err != nil {
		return nil, err
	}
	check := func(b mutation.SelfTestBinding) error {
		return guard(ctx, selftest.WriteChild(b), workspace, selftest.CheckPath(b), func() error { return nil })
	}
	probe := mutation.SelfTestBinding{Identity: a.Owner.identity(mutation.ScopeOwnerSettings, probeID), WorkspaceID: workspace, Version: 2}
	if err := check(probe); err != nil {
		return nil, err
	}
	entries, err := repository.ListSelfTestMarkers(ctx, a.Owner.OwnerID, a.Owner.ProfileID, a.Owner.ComputerID)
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
		if b.WorkspaceID != workspace {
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
	return out, nil
}

// listHistory lists the self-tests of workspace from repository. It discovers
// original identities without renewing them. Every
// returned item is qualified against the current workspace read lease; a
// refused or incomplete inventory is never an empty one.
func (v *Service) listHistory(ctx context.Context, workspace string, repository repo.SelfTestHistoryRepository, a historyAccess) ([]selftest.HistoryEntry, error) {
	if !a.ready() {
		return nil, ErrUnavailable
	}
	if !mutation.Identifier(workspace, 120) {
		return nil, a.Invalid()
	}
	if err := a.Confirm(ctx); err != nil {
		return nil, err
	}
	if repository == nil {
		return nil, a.Unavailable()
	}
	guard, err := a.Guard(ctx)
	if err != nil {
		return nil, err
	}
	probe := a.Owner.identity(mutation.ScopeConnector, probeID+"-st2-write")
	checkWorkspace := func() error {
		return guard(ctx, probe, workspace, mutation.ScratchPath(probeID)+"/check.txt", func() error { return nil })
	}
	if err := checkWorkspace(); err != nil {
		return nil, err
	}
	entries, err := repository.ListSelfTests(ctx, a.Owner.OwnerID, a.Owner.ProfileID, a.Owner.ComputerID)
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
		if b.WorkspaceID != workspace {
			continue
		}
		if err := guard(ctx, selftest.WriteChild(b), workspace, selftest.CheckPath(b), func() error { return nil }); err != nil {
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
	return out, nil
}

// observeParent reads only the original parent of binding in repository. It cannot create, restore,
// resume or repeat a child; missing and Prepared are unknown. The current
// read lease is checked before and after repository IO. The report is unknown
// unless disclosed, and unknown beside an error.
func (v *Service) observeParent(ctx context.Context, binding mutation.SelfTestBinding, repository repo.SelfTestRepository, a historyAccess) (selftest.Report, error) {
	unknown := selftest.Report{Status: "unknown"}
	if !a.ready() {
		return unknown, ErrUnavailable
	}
	if !binding.Valid() || !a.owns(binding) {
		return unknown, a.Invalid()
	}
	if err := a.Confirm(ctx); err != nil {
		return unknown, err
	}
	if repository == nil {
		return unknown, a.Unavailable()
	}
	guard, err := a.Guard(ctx)
	if err != nil {
		return unknown, err
	}
	child, path := selftest.WriteChild(binding), selftest.CheckPath(binding)
	if err := guard(ctx, child, binding.WorkspaceID, path, func() error { return nil }); err != nil {
		return unknown, err
	}
	record, err := repository.LoadSelfTest(ctx, binding)
	if err != nil {
		return unknown, err
	}
	var disclosed selftest.Report
	err = guard(ctx, child, binding.WorkspaceID, path, func() error {
		if record == nil {
			disclosed = unknown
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
	return disclosed, nil
}
