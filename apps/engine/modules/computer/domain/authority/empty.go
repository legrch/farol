package authority

// NoAccess describes an explicit empty policy, not a missing or revoked grant.
// Identity, generation, expiry and current consent still require their normal
// admission checks. This policy cannot authorize filesystem or process effects.
func (p Policy) NoAccess() bool {
	return len(p.Workspaces) == 0 && len(p.ExcludedPaths) == 0 &&
		len(p.Capabilities) == 0 && p.Network == NoNetwork && p.Commands == NoCommands
}

func (a Approval) NoAccess() bool {
	return approvalPolicy(a).NoAccess()
}

// WithoutFolders identifies the shell-only approval independent of folder access.
func (a Approval) WithoutFolders() bool {
	return approvalPolicy(a).WithoutFolders()
}

func (p Policy) WithoutFolders() bool {
	return len(p.Workspaces) == 0 && len(p.ExcludedPaths) == 0 && p.Commands == FullCommands && p.Network == ApprovedNetwork && len(p.Capabilities) == 1 && p.Capabilities[0] == Shell
}

// Folderless reports that the approval and the participant both name no folder.
// A full approval produces an empty participant when no writer is composed.
func Folderless(a Approval, p Participant) bool {
	if p.Grant.Policy.NoAccess() && p.MutationOwnership == NoOwnership {
		return a.NoAccess() || a.WithoutFolders()
	}
	return a.WithoutFolders() && p.Grant.Policy.WithoutFolders() && p.MutationOwnership == TaskOwnership
}
