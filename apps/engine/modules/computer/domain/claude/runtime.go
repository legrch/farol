package claude

import "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

// Runtime holds the projected approval that the session must continue to serve.
type Runtime struct {
	Generation uint64
	Approval   authority.Approval
}

func (r Runtime) Enabled() bool {
	a := r.Approval
	return r.Generation > 0 && r.Generation <= 1<<53-1 && a.Generation > 0 && len(a.Workspaces) > 0 &&
		a.Network == authority.NoNetwork && (a.Commands == authority.NoCommands || a.Commands == authority.WorkspaceCommands)
}

// Same ignores renewal of the lease. A new computer generation needs a new binding.
func (r Runtime) Same(next Runtime) bool {
	return r.Enabled() && next.Enabled() && authority.SameApprovalPolicy(r.Approval, next.Approval)
}
