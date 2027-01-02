package claude

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Runtime holds the projected approval that the session must continue to serve.
type Runtime struct {
	Generation  uint64
	Wanted      bool
	Publication identity.Publication
	Approval    authority.Approval
}

func (r Runtime) Enabled() bool {
	a := r.Approval
	return r.Wanted && r.Generation > 0 && r.Generation <= 1<<53-1 && a.Generation > 0 && len(a.Workspaces) > 0 &&
		a.Network == authority.NoNetwork && (a.Commands == authority.NoCommands || a.Commands == authority.WorkspaceCommands)
}

// Same keeps a renewed lease only within the same saved choice and publication.
func (r Runtime) Same(next Runtime) bool {
	return r.Enabled() && next.Enabled() && r.Generation == next.Generation && r.Publication == next.Publication &&
		authority.SameApprovalPolicy(r.Approval, next.Approval)
}

// SupersedesFailure requires evidence of another saved choice or policy.
// A missing document or a paused projection gives no such evidence.
func (r Runtime) SupersedesFailure(failed Runtime) bool {
	if r.Generation == 0 {
		return false
	}
	return !r.Wanted || r.Generation != failed.Generation ||
		r.Enabled() && !authority.SameApprovalPolicy(r.Approval, failed.Approval)
}
