package claude

import "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

// Approve intersects the saved choices with the current computer approval.
// The caller marks a workspace ID in sandboxed only after verifying the restricted
// sandbox for that folder. Full command access supplies no such evidence.
func Approve(grant Grant, computer authority.Approval, sandboxed map[string]bool) (authority.Approval, bool) {
	if !grant.Enabled || !grant.Valid() {
		return authority.Approval{}, false
	}
	out := authority.Approval{
		OwnerID: computer.OwnerID, ComputerID: computer.ComputerID, Generation: computer.Generation,
		FilePolicy: computer.FilePolicy, ExpiresAt: computer.ExpiresAt,
		Network: authority.NoNetwork, Commands: authority.NoCommands,
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Search},
	}
	chosen := make(map[string]authority.Access, len(grant.Folders))
	for _, folder := range grant.Folders {
		chosen[folder.WorkspaceID] = folder.Access
	}
	shell := grant.Commands == authority.WorkspaceCommands &&
		computer.Commands.Includes(authority.WorkspaceCommands) && computer.FilePolicy == authority.RootScopedFiles
	write := false
	for _, workspace := range computer.Workspaces {
		access, ok := chosen[workspace.WorkspaceID]
		if !ok {
			continue
		}
		if access != authority.WriteAccess || workspace.Access != authority.WriteAccess {
			workspace.Access = authority.ReadAccess
		}
		write = write || workspace.Access == authority.WriteAccess
		workspace.GitHistoryApproved = false
		workspace.ShellVerified = shell && sandboxed[workspace.WorkspaceID]
		if workspace.ShellVerified {
			out.Commands = authority.WorkspaceCommands
		}
		if workspace.GitMetadata != nil {
			metadata := *workspace.GitMetadata
			workspace.GitMetadata = &metadata
		}
		out.Workspaces = append(out.Workspaces, workspace)
	}
	if len(out.Workspaces) == 0 {
		return authority.Approval{}, false
	}
	remaining := make(map[string]bool, len(out.Workspaces))
	for _, workspace := range out.Workspaces {
		remaining[workspace.WorkspaceID] = true
	}
	for _, exclusion := range computer.ExcludedPaths {
		if remaining[exclusion.WorkspaceID] {
			out.ExcludedPaths = append(out.ExcludedPaths, exclusion)
		}
	}
	if out.Commands == authority.WorkspaceCommands {
		out.Capabilities = append(out.Capabilities, authority.Shell)
	}
	if write {
		out.Capabilities = append(out.Capabilities, authority.Write)
	}
	return out, true
}
