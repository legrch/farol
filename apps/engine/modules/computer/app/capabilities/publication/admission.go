package publication

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Admission returns an admission that is current only while its exact
// fence revision is active. It captures that revision, not a mutable flag:
// a later reactivation never revives an older admitted operation or its
// disclosure. A nil current is refused when the admission is used.
func (s *Capability) Admission(params capabilityport.AdmissionParams) peerport.CurrentTaskAdmission {
	fence := params.Fence
	current := params.Current

	return &activated{
		s:       s,
		fence:   fence,
		current: current,
	}
}

type activated struct {
	s       *Capability
	fence   uint64
	current peerport.CurrentTaskAdmission
}

// WithCurrent holds the fence across the inner current check and inspect,
// so a withdrawal waits for a disclosure in progress. WithCurrent itself,
// entry before inspect included, performs no native IO. Under the port's
// contract (peer.CurrentTaskAdmission), only a mutation's
// WithPublication may perform its one workspace-parent mkdir or its final
// file publication, verification or guarded undo inside inspect; all other
// IO stays outside. Inspect never reenters or mutates the root.
func (a *activated) WithCurrent(ctx context.Context, inspect func(*authority.Binding) error) error {
	if a == nil || a.s == nil {
		// Unreachable through Admission, which never returns a nil admission.
		return errDependencies
	}
	if a.current == nil || ctx == nil || inspect == nil {
		return workspace.Unavailable()
	}
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	a.s.fence.Lock()
	defer a.s.fence.Unlock()
	if !a.s.current(a.fence) {
		return workspace.Unavailable()
	}
	return a.current.WithCurrent(ctx, inspect)
}
