package claude

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Approve intersects the saved choices with the current computer approval.
// The restricted sandbox needs proof for every granted folder, even when the
// owner allows full commands on the computer.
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
		shell = shell && sandboxed[workspace.WorkspaceID]
		if workspace.GitMetadata != nil {
			metadata := *workspace.GitMetadata
			workspace.GitMetadata = &metadata
		}
		out.Workspaces = append(out.Workspaces, workspace)
	}
	if len(out.Workspaces) == 0 {
		return authority.Approval{}, false
	}
	var overlap bool
	out.ExcludedPaths, overlap = exclusions(out.Workspaces, computer.ExcludedPaths)
	shell = shell && !overlap
	for i := range out.Workspaces {
		out.Workspaces[i].ShellVerified = shell
	}
	if shell {
		out.Commands = authority.WorkspaceCommands
		out.Capabilities = append(out.Capabilities, authority.Shell)
	}
	if write {
		out.Capabilities = append(out.Capabilities, authority.Write)
	}
	return out, true
}

// An unselected folder can still exclude files reachable through a chosen root.
// Keep each denial once per workspace so authority can validate the approval.
func exclusions(workspaces []authority.ApprovedWorkspace, paths []authority.Exclusion) ([]authority.Exclusion, bool) {
	selected := make(map[string]bool, len(workspaces))
	for _, workspace := range workspaces {
		selected[workspace.WorkspaceID] = true
	}
	var out []authority.Exclusion
	seen := make(map[[2]string]bool)
	add := func(exclusion authority.Exclusion) {
		key := [2]string{exclusion.WorkspaceID, exclusion.Path}
		if !seen[key] {
			seen[key] = true
			out = append(out, exclusion)
		}
	}
	overlap := false
	for _, exclusion := range paths {
		if selected[exclusion.WorkspaceID] {
			add(exclusion)
			continue
		}
		for _, workspace := range workspaces {
			path, ok := excludedPath(workspace.Root, exclusion.Path)
			if ok {
				overlap = true
				add(authority.Exclusion{WorkspaceID: workspace.WorkspaceID, Path: path, RestrictionSource: exclusion.RestrictionSource})
			}
		}
	}
	return out, overlap
}

// Authority compares denials loosely but validates them under the exact root.
// An exclusion around the whole folder covers the root itself.
func excludedPath(root, path string) (string, bool) {
	if authority.ComparableWithin(path, root) {
		return root, true
	}
	if !authority.ComparableWithin(root, path) {
		return "", false
	}
	if authority.Within(root, path) {
		return path, true
	}
	parts := strings.Split(path, "/")
	return root + "/" + strings.Join(parts[strings.Count(root, "/")+1:], "/"), true
}
