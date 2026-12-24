package settings

import (
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// The most restrictions one saved folder may carry.
const restrictions = 32

// AddCommand approves a folder. The caller has parsed the label and identity
// and supplies the new workspace ID and the owner's home folder.
type AddCommand struct {
	WorkspaceID, Root, Label, Home string
	Access                         authority.Access
	RootIdentity                   *authority.RootIdentity
}

// Add approves a folder that is not already approved by the same root. A root
// that is not canonical is refused after the protection check, which reads it by
// its components, so such a store is still reported as protected.
func Add(state State, cmd AddCommand) (Delta, error) {
	if cmd.Access != authority.ReadAccess && cmd.Access != authority.WriteAccess {
		return Delta{}, InputInvalid
	}
	if Protected(cmd.Root, cmd.Home) {
		return Delta{}, RootProtected
	}
	if slices.ContainsFunc(state.Computer.Workspaces, func(w snapshot.Workspace) bool { return w.Root == cmd.Root }) {
		return settle(state, state), nil
	}
	if !authority.CanonicalPath(cmd.Root) {
		return Delta{}, InputInvalid
	}
	// A publication serves no longer list, so none is made.
	if len(state.Computer.Workspaces) >= authority.ApprovedWorkspaces {
		return Delta{}, FoldersFull
	}
	next := authorize(state)
	next.Computer.Workspaces = append(slices.Clip(next.Computer.Workspaces), snapshot.Workspace{
		WorkspaceID: cmd.WorkspaceID, Root: cmd.Root, Label: cmd.Label, Access: cmd.Access,
		ExcludedPaths: []string{}, RootIdentity: copied(cmd.RootIdentity),
	})
	next.Step = withdrawn(next.Step, "Check access to this workspace.")
	next.Step.Configured = true
	return settle(state, next), nil
}

// Remove withdraws the approval of a folder.
func Remove(state State, workspaceID string) (Delta, error) {
	if find(state.Computer, workspaceID) == nil {
		return Delta{}, FolderMissing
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
		return Delta{}, InputInvalid
	}
	current := find(state.Computer, workspaceID)
	if current == nil {
		return Delta{}, FolderMissing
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
		return Delta{}, InputInvalid
	}
	prefix := strings.TrimSuffix(current.Root, "/") + "/"
	seen := map[string]bool{}
	for _, path := range paths {
		if seen[path] || path == current.Root || !authority.CanonicalPath(path) || !strings.HasPrefix(path, prefix) {
			return Delta{}, InputInvalid
		}
		seen[path] = true
	}
	next := edit(authorize(state), workspaceID, func(w snapshot.Workspace) snapshot.Workspace {
		w.ExcludedPaths = slices.Clone(paths)
		w.GitHistoryApproved = new(false)
		return w
	})
	next.Step = changedAuthority(next.Step, "Verify read access after changing exclusions.")
	return settle(state, next), nil
}

// SetAccess changes what a folder may be used for, which always withdraws its
// Git history grant.
func SetAccess(state State, workspaceID string, access authority.Access) (Delta, error) {
	current := find(state.Computer, workspaceID)
	if current == nil {
		return Delta{}, FolderMissing
	}
	if current.Access == access {
		return Delta{}, nil
	}
	if access != authority.ReadAccess && access != authority.WriteAccess {
		return Delta{}, InputInvalid
	}
	next := edit(authorize(state), workspaceID, func(w snapshot.Workspace) snapshot.Workspace {
		w.Access = access
		w.GitHistoryApproved = new(false)
		return w
	})
	next.Step = changedAuthority(next.Step, "Verify "+string(access)+" access after changing workspace access.")
	return settle(state, next), nil
}

// SetHistory grants or withdraws Git history. A grant needs workspace commands
// and a bound folder the Computer step verified at this generation; withdrawing
// is never refused.
func SetHistory(state State, workspaceID string, approved bool) (Delta, error) {
	current := find(state.Computer, workspaceID)
	if current == nil {
		return Delta{}, FolderMissing
	}
	if approved {
		verified := state.Step.Verified
		if state.Computer.Commands != authority.WorkspaceCommands || current.RootIdentity == nil ||
			verified == nil || verified.WorkspaceID == nil || *verified.WorkspaceID != workspaceID ||
			verified.ConfigRevision != state.Computer.Generation {
			return Delta{}, InputInvalid
		}
	}
	if current.GitHistoryApproved != nil && *current.GitHistoryApproved == approved {
		return Delta{}, nil
	}
	next := edit(authorize(state), workspaceID, func(w snapshot.Workspace) snapshot.Workspace {
		w.GitHistoryApproved = new(approved)
		return w
	})
	next.Step = changedAuthority(next.Step, "Verify workspace access after changing Git history authority.")
	return settle(state, next), nil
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

func find(computer snapshot.Computer, workspaceID string) *snapshot.Workspace {
	for i := range computer.Workspaces {
		if computer.Workspaces[i].WorkspaceID == workspaceID {
			return &computer.Workspaces[i]
		}
	}
	return nil
}

func edit(state State, workspaceID string, change func(snapshot.Workspace) snapshot.Workspace) State {
	state.Computer.Workspaces = each(state.Computer.Workspaces, func(w snapshot.Workspace) snapshot.Workspace {
		if w.WorkspaceID == workspaceID {
			return change(w)
		}
		return w
	})
	return state
}
