package process

import (
	"context"
	"strconv"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
)

// WorkspaceObservation holds only the original approved workspace values. It
// owns no process, execution lease, admission, clock, policy or retained native
// descriptor. Application read admission must gate every call outside owners.
type WorkspaceObservation struct {
	selected clientport.ObservedWorkspace
	observe  func(context.Context, workspace.Root) (workspace.Root, error)
}

var _ clientport.ObservationWorkspace = (*WorkspaceObservation)(nil)

// NewObservationWorkspace is trusted composition, not a request/lookup API.
// original must be the SAME workspace/root/identity captured for the admitted
// process. Construction copies values without observing the host. Every later
// call reuses filesystem's actual no-follow root opener and final recheck;
// neither this constructor nor observation qualifies Shell or refreshes rights.
func NewObservationWorkspace(original clientport.ObservedWorkspace) (*WorkspaceObservation, error) {
	return newObservationWorkspace(original, filesystemclient.ObserveRoot)
}

// The private boundary exists for CPU fixtures only. No caller/request can
// install a mutable callback or select another measurement mechanism.
func newObservationWorkspace(original clientport.ObservedWorkspace, observe func(context.Context, workspace.Root) (workspace.Root, error)) (*WorkspaceObservation, error) {
	decimal := func(value string) bool {
		n, err := strconv.ParseUint(value, 10, 64)
		return err == nil && strconv.FormatUint(n, 10) == value
	}
	if observe == nil || !bindingID(original.WorkspaceID) || !absolutePolicyPath(original.Root) ||
		!decimal(original.RootIdentity.Device) || !decimal(original.RootIdentity.Inode) {
		return nil, &domain.NativeFailure{}
	}
	return &WorkspaceObservation{
		selected: original,
		observe:  observe,
	}, nil
}

// ObserveWorkspace reobserves one fixed selection on EVERY call, including
// after the original execution lease expires. A missing/replaced/link/type/owner
// root is refused by the existing filesystem adapter. Failure returns no
// positive observation and causes no automatic retry, alternate path or effect.
func (w *WorkspaceObservation) ObserveWorkspace(ctx context.Context) (*clientport.ObservedWorkspace, error) {
	if w == nil || w.observe == nil || ctx == nil || ctx.Err() != nil {
		return nil, &domain.NativeFailure{}
	}
	selected := workspace.Root{
		Path:   w.selected.Root,
		Device: w.selected.RootIdentity.Device,
		Inode:  w.selected.RootIdentity.Inode,
	}
	measured, err := w.observe(ctx, selected)
	if err != nil || measured != selected || ctx.Err() != nil {
		// Native errors/paths remain private. Observation refusal cannot be
		// interpreted as a process outcome or permission to execute again.
		return nil, &domain.NativeFailure{}
	}
	out := w.selected
	return &out, nil
}
