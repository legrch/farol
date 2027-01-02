package claude

import (
	"slices"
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
	files := []authority.Capability{authority.List, authority.Read, authority.Search}
	for _, required := range files {
		if !slices.Contains(computer.Capabilities, required) {
			return authority.Approval{}, false
		}
	}
	out := authority.Approval{
		OwnerID:      computer.OwnerID,
		ComputerID:   computer.ComputerID,
		Generation:   computer.Generation,
		FilePolicy:   computer.FilePolicy,
		ExpiresAt:    computer.ExpiresAt,
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		Capabilities: files,
	}
	chosen := make(map[string]authority.Access, len(grant.Folders))
	for _, folder := range grant.Folders {
		chosen[folder.WorkspaceID] = folder.Access
	}
	shell := grant.Commands == authority.WorkspaceCommands &&
		computer.Commands.Includes(authority.WorkspaceCommands) && computer.FilePolicy == authority.RootScopedFiles &&
		slices.Contains(computer.Capabilities, authority.Shell)
	canWrite := slices.Contains(computer.Capabilities, authority.Write)
	write := false
	for _, workspace := range computer.Workspaces {
		access, ok := chosen[workspace.WorkspaceID]
		if !ok {
			continue
		}
		if !canWrite || access != authority.WriteAccess || workspace.Access != authority.WriteAccess {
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
	if len(out.ExcludedPaths) > authority.ApprovedExclusions {
		return authority.Approval{}, false
	}
	shell = shell && len(out.Workspaces) == len(chosen) && !overlap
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
// Derive merges the Store's selected exclusions first, then the admission's.
// Keep that order so both approvals produce the same participant.
func exclusions(workspaces []authority.ApprovedWorkspace, paths []authority.Exclusion) ([]authority.Exclusion, bool) {
	selected := make(map[string]bool, len(workspaces))
	for _, workspace := range workspaces {
		selected[workspace.WorkspaceID] = true
	}
	var out []authority.Exclusion
	for _, exclusion := range paths {
		if selected[exclusion.WorkspaceID] {
			out = append(out, exclusion)
		}
	}
	original := len(out)
	overlap := false
	for _, exclusion := range paths {
		if selected[exclusion.WorkspaceID] {
			continue
		}
		for _, workspace := range workspaces {
			path, ok := excludedPath(workspace.Root, exclusion.Path)
			if !ok {
				continue
			}
			overlap = true
			out = addRemapped(out, original, authority.Exclusion{
				WorkspaceID:       workspace.WorkspaceID,
				Path:              path,
				RestrictionSource: exclusion.RestrictionSource,
			})
		}
	}
	return out, overlap
}

// A later parent can replace earlier remaps, but the Store keeps every original.
func addRemapped(paths []authority.Exclusion, original int, candidate authority.Exclusion) []authority.Exclusion {
	for _, existing := range paths {
		if existing.WorkspaceID == candidate.WorkspaceID && authority.ComparableWithin(existing.Path, candidate.Path) {
			return paths
		}
	}
	remapped := slices.DeleteFunc(paths[original:], func(existing authority.Exclusion) bool {
		return existing.WorkspaceID == candidate.WorkspaceID && authority.ComparableWithin(candidate.Path, existing.Path)
	})
	return append(paths[:original+len(remapped)], candidate)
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
