package settings

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// The most restrictions one saved folder may carry.
const restrictions = 32

// AddCommand approves a folder. The caller has parsed the label and identity
// and supplies the new workspace ID and the owner's home folder.
type AddCommand struct {
	WorkspaceID  string
	Root         string
	Label        string
	Home         string
	Access       authority.Access
	RootIdentity *authority.RootIdentity
}

// Add approves a folder that is not already approved by the same root. A root
// that is not canonical is refused after the protection check, which reads it by
// its components, so such a store is still reported as protected.
func Add(state State, cmd AddCommand) (Delta, error) {
	if !folder.ValidAccess(cmd.Access) {
		return Delta{}, domain.ErrSettingsInput
	}
	if Protected(cmd.Root, cmd.Home) {
		return Delta{}, domain.ErrRootProtected
	}
	if state.AtRoot(cmd.Root) != nil {
		return settle(state, state), nil
	}
	if !authority.CanonicalPath(cmd.Root) {
		return Delta{}, domain.ErrSettingsInput
	}
	// A publication serves no longer list, so none is made.
	if len(state.Computer.Workspaces) >= authority.ApprovedWorkspaces {
		return Delta{}, domain.ErrFoldersFull
	}
	next := authorize(state)
	next.Computer.Workspaces = append(slices.Clip(next.Computer.Workspaces), snapshot.Workspace{
		WorkspaceID:   cmd.WorkspaceID,
		Root:          cmd.Root,
		Label:         cmd.Label,
		Access:        cmd.Access,
		ExcludedPaths: []string{},
		RootIdentity:  copied(cmd.RootIdentity),
	})
	next.Step = withdrawn(next.Step, "Check access to this workspace.")
	next.Step.Configured = true
	return settle(state, next), nil
}

// Remove withdraws the approval of a folder.
func Remove(state State, workspaceID string) (Delta, error) {
	if state.Folder(workspaceID) == nil {
		return Delta{}, domain.ErrFolderMissing
	}
	next := authorize(state)
	next.Computer.Workspaces = slices.DeleteFunc(slices.Clone(next.Computer.Workspaces), func(w snapshot.Workspace) bool { return w.WorkspaceID == workspaceID })
	needs := "Add a read-only workspace."
	next.Step.Configured = len(next.Computer.Workspaces) > 0
	if next.Step.Configured {
		needs = "Verify read access to an approved workspace."
	}
	next.Step = withdrawn(next.Step, needs)
	return settle(state, next), nil
}

// Exclude replaces the restrictions of a folder. Each one must name something
// strictly inside the folder: the root itself would deny nothing.
func Exclude(state State, workspaceID string, paths []string) (Delta, error) {
	if len(paths) > restrictions {
		return Delta{}, domain.ErrSettingsInput
	}
	current := state.Folder(workspaceID)
	if current == nil {
		return Delta{}, domain.ErrFolderMissing
	}
	if slices.Equal(current.ExcludedPaths, paths) {
		return settle(state, state), nil
	}
	// Nor more excluded paths in all. A list may shrink while there are more.
	total := len(paths)
	for _, w := range state.Computer.Workspaces {
		if w.WorkspaceID != workspaceID {
			total += len(w.ExcludedPaths)
		}
	}
	if len(paths) > len(current.ExcludedPaths) && total > authority.ApprovedExclusions {
		return Delta{}, domain.ErrSettingsInput
	}
	if !folder.ValidExclusions(current.Root, paths) {
		return Delta{}, domain.ErrSettingsInput
	}
	updated := *current
	updated.ExcludedPaths = slices.Clone(paths)
	updated.GitHistoryApproved = new(false)
	return changeFolder(state, updated, "Verify read access after changing exclusions."), nil
}

// SetAccess changes what a folder may be used for, which always withdraws its
// Git history grant.
func SetAccess(state State, workspaceID string, access authority.Access) (Delta, error) {
	current := state.Folder(workspaceID)
	if current == nil {
		return Delta{}, domain.ErrFolderMissing
	}
	if current.Access == access {
		return Delta{}, nil
	}
	if !folder.ValidAccess(access) {
		return Delta{}, domain.ErrSettingsInput
	}
	updated := *current
	updated.Access = access
	updated.GitHistoryApproved = new(false)
	return changeFolder(state, updated, "Verify "+string(access)+" access after changing workspace access."), nil
}

// SetHistory grants or withdraws Git history. A grant needs workspace or full commands
// and a bound folder the Computer step verified at this generation; withdrawing
// is never refused.
func SetHistory(state State, workspaceID string, approved bool) (Delta, error) {
	current := state.Folder(workspaceID)
	if current == nil {
		return Delta{}, domain.ErrFolderMissing
	}
	if approved && (!state.Computer.Commands.Includes(authority.WorkspaceCommands) || current.RootIdentity == nil || !state.Verified(workspaceID)) {
		return Delta{}, domain.ErrSettingsInput
	}
	if current.GitHistoryApproved != nil && *current.GitHistoryApproved == approved {
		return Delta{}, nil
	}
	updated := *current
	updated.GitHistoryApproved = new(approved)
	return changeFolder(state, updated, "Verify workspace access after changing Git history authority."), nil
}

// changeFolder withdraws the previous verification for every owner edit.
func changeFolder(state State, updated snapshot.Workspace, needs string) Delta {
	next := replace(authorize(state), updated)
	next.Step = changedAuthority(next.Step, needs)
	return settle(state, next)
}

// authorize starts a change of what the owner approves: a new revision under a
// new approval generation.
func authorize(state State) State {
	state.Revision++
	state.Computer.Generation++
	return state
}

// withdrawn is a Computer step whose verification no longer stands. It starts
// over under the new choice, which also ends the mark of an unknown file effect.
func withdrawn(step snapshot.Readiness, needs string) snapshot.Readiness {
	step.OutcomeUnknown = false
	step.Reachable = snapshot.ReachUnknown
	step.Verified = nil
	step.NeedsAction = &needs
	return step
}

// changedAuthority also forgets why the step was unavailable.
func changedAuthority(step snapshot.Readiness, needs string) snapshot.Readiness {
	step = withdrawn(step, needs)
	step.Configured = true
	step.Unavailable = nil
	return step
}

// copied keeps an answer from changing when the caller reuses its command.
func copied[T any](value *T) *T {
	if value == nil {
		return nil
	}
	return new(*value)
}

// Folder looks up a saved folder by its stable ID, regardless of its label.
func (s State) Folder(id string) *snapshot.Workspace {
	for i := range s.Computer.Workspaces {
		w := &s.Computer.Workspaces[i]
		if w.WorkspaceID == id {
			return w
		}
	}
	return nil
}

// AtRoot identifies a repeated pick even if the owner chose another label.
func (s State) AtRoot(root string) *snapshot.Workspace {
	for i := range s.Computer.Workspaces {
		w := &s.Computer.Workspaces[i]
		if w.Root == root {
			return w
		}
	}
	return nil
}

// Verified reports which folder the current Computer step names. A caller
// that needs a physical binding must also require its root identity.
func (s State) Verified(id string) bool {
	v := s.Step.Verified
	return v != nil && v.WorkspaceID != nil && *v.WorkspaceID == id && v.ConfigRevision == s.Computer.Generation
}

// replace updates a folder already located in this snapshot.
func replace(state State, updated snapshot.Workspace) State {
	state.Computer.Workspaces = slices.Clone(state.Computer.Workspaces)
	*state.Folder(updated.WorkspaceID) = updated
	return state
}

// narrowClaude applies a withdrawal in the same revision as the Computer edit.
// Other edits preserve the grant, including a disabled owner's stale choices.
func narrowClaude(next, patch *document.Object) (*document.Object, error) {
	if next.At("connectors.claude") == nil {
		return next, nil
	}
	removed := patch.Text("removed")
	lowered := map[string]bool{}
	for _, member := range patch.List("folders") {
		selection := member.(*document.Object)
		if selection.Text("access") == string(authority.ReadAccess) {
			lowered[selection.Text("workspaceId")] = true
		}
	}
	if removed == "" && len(lowered) == 0 {
		return next, nil
	}
	grant := Claude(next)
	changed := false
	kept := grant.Folders[:0]
	for _, selection := range grant.Folders {
		if selection.WorkspaceID == removed {
			changed = true
			continue
		}
		if lowered[selection.WorkspaceID] && selection.Access == authority.WriteAccess {
			selection.Access = authority.ReadAccess
			changed = true
		}
		kept = append(kept, selection)
	}
	if !changed {
		return next, nil
	}
	grant.Folders = kept
	if len(kept) == 0 {
		grant.Enabled = false
	}
	return saveClaude(next, grant)
}
