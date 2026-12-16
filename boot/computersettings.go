package boot

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	browsesvc "github.com/legrch/farol/modules/computer/app/services/browse"
	browsect "github.com/legrch/farol/modules/computer/contracts/browse"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

type ownerApprovalStore interface {
	WithOwnerApproval(context.Context, func(accessrepo.Status, *authority.Approval) error) error
}

// One Settings call captures the publication and the store revision at its first
// authority check. Chat participant admission can precede this call, but cannot
// change that revision while the native result is being prepared. No Task/Turn
// is created for a Settings action, and no request path becomes an approval.
type settingsApproval struct {
	root        *ComputerIngress
	store       ownerApprovalStore
	publication knownComputerPublication
	revision    uint64
	observed    bool
}

func (a *settingsApproval) WithCurrent(ctx context.Context, inspect func(*authority.Approval) error) error {
	if ctx == nil || ctx.Err() != nil || inspect == nil {
		return workspacect.StoreUnavailable()
	}
	// A renewal publishes to the same Store, then acknowledges its current
	// projection under this barrier. Never expose an unacknowledged new expiry.
	a.root.approvalProjection.RLock()
	defer a.root.approvalProjection.RUnlock()
	fence, err := strconv.ParseUint(a.publication.receipt.Fence, 10, 64)
	if err != nil || fence == 0 {
		return workspacect.StoreUnavailable()
	}
	published, err := strconv.ParseUint(a.publication.receipt.StoreRevision, 10, 64)
	if err != nil || published == 0 {
		return workspacect.StoreUnavailable()
	}
	return a.store.WithOwnerApproval(ctx, func(status accessrepo.Status, current *authority.Approval) error {
		// Access owner -> activation -> root state, matching the existing join.
		a.root.guard.mu.Lock()
		defer a.root.guard.mu.Unlock()
		a.root.mu.Lock()
		defer a.root.mu.Unlock()
		held := a.root.current()
		if held.Unknown || held.Exhausted || held.Revision != fence ||
			a.root.publication == nil || a.root.publication.receipt != a.publication.receipt ||
			!status.ApprovalPresent || status.Revision < published || current == nil ||
			current.OwnerID != a.root.ownerID || current.ComputerID != a.root.computerID ||
			status.Generation != a.publication.approval.Generation ||
			!authority.SameApprovalPolicy(*current, a.publication.approval) ||
			!current.ExpiresAt.Equal(a.root.publication.current().ExpiresAt) || ctx.Err() != nil {
			return workspacect.StoreUnavailable()
		}
		if status.Revision < a.root.publication.refreshCount {
			return workspacect.StoreUnavailable()
		}
		// Only acknowledged expiry-only commits are transparent to a fixed
		// Settings lease. Every other Store revision still invalidates it.
		revision := status.Revision - a.root.publication.refreshCount
		if a.observed && a.revision != revision {
			return workspacect.StoreUnavailable()
		}
		a.revision, a.observed = revision, true
		copy := current.Clone()
		return inspect(&copy)
	})
}

func (s *ComputerIngress) settingsAuthority(ctx context.Context, requested wire.ComputerAuthorityPublication) (*settingsApproval, error) {
	if ctx == nil || ctx.Err() != nil || s.native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	store, ok := s.store.(ownerApprovalStore)
	if !ok {
		return nil, workspacect.StoreUnavailable()
	}
	s.mu.Lock()
	p := s.publication
	valid := !s.unknown() && p != nil && p.receipt == requested
	var publication knownComputerPublication
	if valid {
		publication = knownComputerPublication{receipt: p.receipt, approval: p.approval.Clone()}
	}
	s.mu.Unlock()
	if !valid {
		return nil, workspacect.StoreUnavailable()
	}
	return &settingsApproval{root: s, store: store, publication: publication}, nil
}

func (s *ComputerIngress) settingsContract(ctx context.Context, requested wire.ComputerAuthorityPublication) (*browsect.Contract, error) {
	current, err := s.settingsAuthority(ctx, requested)
	if err != nil {
		return nil, err
	}
	var clock computerport.Clock = s.clock
	if clock == nil {
		clock = accessrepo.Clock{}
	}
	return browsect.New(browsesvc.New(current, s.native, clock)), nil
}

func (s *ComputerIngress) settingsList(ctx context.Context, in wire.ComputerSettingsListRequest) (*wire.ComputerSettingsListResponse, error) {
	if ctx == nil || ctx.Err() != nil || desktop.ValidateValue("ComputerSettingsListRequest", in) != nil || s.native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	if err := s.refreshCurrentApproval(ctx); err != nil {
		return nil, err
	}
	contract, err := s.settingsContract(ctx, in.Publication)
	if err != nil {
		return nil, err
	}
	result, err := contract.List(ctx, browsect.ListRequest{WorkspaceID: in.WorkspaceId, RelativePath: in.RelativePath})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, workspacect.StoreUnavailable()
	}
	entries := result.Entries
	if entries == nil {
		entries = []string{}
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	return &wire.ComputerSettingsListResponse{
		Publication: in.Publication, WorkspaceId: result.WorkspaceID, RelativePath: result.RelativePath,
		Root:    wire.ComputerSettingsRoot{Path: result.Root.Path, Device: result.Root.Device, Inode: result.Root.Inode},
		Entries: encoded, Truncated: result.Truncated,
	}, nil
}

func (s *ComputerIngress) settingsListMethod() desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerSettingsListRequest", r.Body) != nil {
			return desktop.InvalidRequest()
		}
		var body wire.ComputerSettingsListRequest
		if json.Unmarshal(r.Body, &body) != nil {
			return desktop.InvalidRequest()
		}
		value, err := s.settingsList(ctx, body)
		var failure *browsect.Failure
		if errors.As(err, &failure) {
			return &desktop.Outcome{Status: "refused", Code: failure.Code}, nil
		}
		return desktop.Result(value, err)
	}}
}

func (s *ComputerIngress) settingsInspect(ctx context.Context, in wire.ComputerSettingsInspectRequest) (*wire.ComputerSettingsInspectResponse, error) {
	if ctx == nil || ctx.Err() != nil || desktop.ValidateValue("ComputerSettingsInspectRequest", in) != nil || s.native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	if err := s.refreshCurrentApproval(ctx); err != nil {
		return nil, err
	}
	contract, err := s.settingsContract(ctx, in.Publication)
	if err != nil {
		return nil, err
	}
	result, err := contract.Inspect(ctx, browsect.InspectRequest{WorkspaceID: in.WorkspaceId, RelativePath: in.RelativePath})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, workspacect.StoreUnavailable()
	}
	out := &wire.ComputerSettingsInspectResponse{
		Publication: in.Publication, WorkspaceId: result.WorkspaceID, RelativePath: result.RelativePath,
		Root: wire.ComputerSettingsRoot{Path: result.Root.Path, Device: result.Root.Device, Inode: result.Root.Inode},
	}
	out.WritableByOthers = result.WritableFlag()
	return out, nil
}

func (s *ComputerIngress) settingsInspectMethod() desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerSettingsInspectRequest", r.Body) != nil {
			return desktop.InvalidRequest()
		}
		var body wire.ComputerSettingsInspectRequest
		if json.Unmarshal(r.Body, &body) != nil {
			return desktop.InvalidRequest()
		}
		value, err := s.settingsInspect(ctx, body)
		var failure *browsect.Failure
		if errors.As(err, &failure) {
			return &desktop.Outcome{Status: "refused", Code: failure.Code}, nil
		}
		return desktop.Result(value, err)
	}}
}

// Snapshot reads full raw-byte identity under the same owner publication. It
// creates no Chat/Task admission and returns no file body to the host or UI.
func (s *ComputerIngress) settingsSnapshot(ctx context.Context, in wire.ComputerSettingsSnapshotRequest) (*wire.ComputerSettingsSnapshotResponse, error) {
	if desktop.ValidateValue("ComputerSettingsSnapshotRequest", in) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	if err := s.refreshCurrentApproval(ctx); err != nil {
		return nil, err
	}
	contract, err := s.settingsContract(ctx, in.Publication)
	if err != nil {
		return nil, err
	}
	result, err := contract.Snapshot(ctx, browsect.SnapshotRequest{WorkspaceID: in.WorkspaceId, RelativePath: in.RelativePath})
	if err != nil {
		return nil, err
	}
	if result == nil || result.Bytes > 262144 {
		return nil, workspacect.StoreUnavailable()
	}
	return &wire.ComputerSettingsSnapshotResponse{Publication: in.Publication, WorkspaceId: result.WorkspaceID, RelativePath: result.RelativePath,
		Root: wire.ComputerSettingsRoot{Path: result.Root.Path, Device: result.Root.Device, Inode: result.Root.Inode}, Bytes: uint32(result.Bytes), Sha256: result.SHA256}, nil
}

func (s *ComputerIngress) settingsSnapshotMethod() desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerSettingsSnapshotRequest", r.Body) != nil {
			return desktop.InvalidRequest()
		}
		var body wire.ComputerSettingsSnapshotRequest
		if json.Unmarshal(r.Body, &body) != nil {
			return desktop.InvalidRequest()
		}
		value, err := s.settingsSnapshot(ctx, body)
		var failure *browsect.Failure
		if errors.As(err, &failure) {
			return &desktop.Outcome{Status: "refused", Code: failure.Code}, nil
		}
		return desktop.Result(value, err)
	}}
}
