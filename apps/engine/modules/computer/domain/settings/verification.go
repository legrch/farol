package settings

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Folders are bound by path: a saved device and inode pair is evidence, never
// rewritten once bound, and only an unbound folder takes a measurement. The
// times, identities and IDs here were measured and parsed by the caller.

// CheckCommand records one folder access check.
type CheckCommand struct {
	WorkspaceID        string
	ExpectedGeneration uint64
	BuildID, CheckID   string
	RootIdentity       authority.RootIdentity
	Success            bool
	WritableByOthers   bool
	At                 string
}

// Check rebuilds the folder's check, never merging it: a failed check leaves
// none.
func Check(state State, cmd CheckCommand) (Delta, error) {
	current := find(state.Computer, cmd.WorkspaceID)
	if current == nil {
		return Delta{}, FolderMissing
	}
	if state.Computer.Generation != cmd.ExpectedGeneration || current.RootIdentity == nil {
		return Delta{}, RootChanged
	}
	next := edit(revise(state), cmd.WorkspaceID, func(w snapshot.Workspace) snapshot.Workspace {
		w.AccessCheck = nil
		if cmd.Success {
			measured := cmd.RootIdentity
			if w.RootIdentity != nil {
				measured = *w.RootIdentity
			}
			w.AccessCheck = &snapshot.AccessCheck{
				CheckID: cmd.CheckID, ComputerGeneration: cmd.ExpectedGeneration, BuildID: cmd.BuildID,
				VerifiedAt: cmd.At, RootIdentity: measured, WritableByOthers: cmd.WritableByOthers,
			}
		}
		return w
	})
	return settle(state, advance(state, next)), nil
}

// BindCommand binds a folder saved without an identity to the measured one.
type BindCommand struct {
	WorkspaceID      string
	ExpectedRevision uint64
	ExpectedRoot     string
	RootIdentity     authority.RootIdentity
}

// bindable refuses to add a folder without identity to what a publication
// serves where it would not hold it: the whole list would then be served to
// none. An older profile may hold such a folder beside a full list.
func bindable(computer snapshot.Computer, folder *snapshot.Workspace) error {
	if folder.RootIdentity != nil {
		return nil
	}
	served, excluded := 0, len(folder.ExcludedPaths)
	for _, w := range computer.Workspaces {
		if w.RootIdentity != nil {
			served, excluded = served+1, excluded+len(w.ExcludedPaths)
		}
	}
	switch {
	case served >= authority.ApprovedWorkspaces:
		return FoldersFull
	case len(folder.ExcludedPaths) > 0 && excluded > authority.ApprovedExclusions:
		return InputInvalid
	}
	return nil
}

// Bind records the measurement. It is not a successful check, so the folder's
// last check is withdrawn.
func Bind(state State, cmd BindCommand) (Delta, error) {
	current := find(state.Computer, cmd.WorkspaceID)
	if current == nil {
		return Delta{}, FolderMissing
	}
	if state.Revision != cmd.ExpectedRevision || current.Root != cmd.ExpectedRoot || current.RootIdentity != nil {
		return Delta{}, RootChanged
	}
	if err := bindable(state.Computer, current); err != nil {
		return Delta{}, err
	}
	next := edit(revise(state), cmd.WorkspaceID, func(w snapshot.Workspace) snapshot.Workspace {
		identity := cmd.RootIdentity
		w.RootIdentity, w.AccessCheck = &identity, nil
		return w
	})
	return settle(state, advance(state, next)), nil
}

// VerifyCommand records the owner's verification of a folder. The desktop reads
// its clock twice, so the folder check and the step keep their own times.
type VerifyCommand struct {
	WorkspaceID                string
	Profile, RuntimeGeneration string
	BuildID, Protocol, CheckID string
	CheckedAt, VerifiedAt      string
	RootIdentity               authority.RootIdentity
	WritableByOthers           bool
	GitMetadata                *Next[authority.GitMetadata] // nil: not measured; a nil Value: inside the root
	ExpectedGeneration         *uint64
	ExpectedRoot               *string
	// Unmarked says that the check began while no unknown file effect was marked,
	// so that it says nothing about one marked since.
	Unmarked bool
}

// Verify binds an unbound folder, records its check and the Computer step's
// verification, and approves exactly the Git metadata that was observed.
// Changed metadata withdraws the Git history grant. A verification ends the mark
// of an unknown file effect.
func Verify(state State, cmd VerifyCommand) (Delta, error) {
	current := find(state.Computer, cmd.WorkspaceID)
	if current == nil {
		return Delta{}, FolderMissing
	}
	if cmd.Unmarked && state.Step.OutcomeUnknown {
		return Delta{}, CheckOutdated
	}
	if cmd.ExpectedGeneration != nil && state.Computer.Generation != *cmd.ExpectedGeneration ||
		cmd.ExpectedRoot != nil && current.Root != *cmd.ExpectedRoot {
		return Delta{}, RootChanged
	}
	if err := bindable(state.Computer, current); err != nil {
		return Delta{}, err
	}
	identity := cmd.RootIdentity
	if current.RootIdentity != nil {
		identity = *current.RootIdentity
	}
	next := edit(revise(state), cmd.WorkspaceID, func(w snapshot.Workspace) snapshot.Workspace {
		if observed := cmd.GitMetadata; observed != nil {
			if !sameMetadata(w.GitMetadata, observed.Value) && !firstPrimary(w, observed.Value) {
				w.GitHistoryApproved = new(false)
			}
			w.GitMetadata = copied(observed.Value)
		}
		bound := identity
		w.RootIdentity = &bound
		w.AccessCheck = &snapshot.AccessCheck{
			CheckID: cmd.CheckID, ComputerGeneration: state.Computer.Generation, BuildID: cmd.BuildID,
			VerifiedAt: cmd.CheckedAt, RootIdentity: identity, WritableByOthers: cmd.WritableByOthers,
		}
		return w
	})
	workspaceID := cmd.WorkspaceID
	next.Step = snapshot.Readiness{
		Configured: true,
		Reachable:  snapshot.Reachable,
		Verified: &snapshot.Verification{
			Profile: cmd.Profile, ConfigRevision: state.Computer.Generation, WorkspaceID: &workspaceID,
			RuntimeGeneration: cmd.RuntimeGeneration, BuildID: cmd.BuildID, Protocol: cmd.Protocol, VerifiedAt: cmd.VerifiedAt,
		},
	}
	return settle(state, advance(state, next)), nil
}

// Load is the change a saved state needs before anything reads it: a
// verification of a folder without identity is withdrawn.
func Load(state State) Delta { return settle(state, state) }

// settle ends every change. A verification stands only for a folder that
// carries the identity it was made for, so no consumer can take a pathname for
// the folder the owner approved.
func settle(before, after State) Delta {
	if verified := after.Step.Verified; verified != nil {
		var folder *snapshot.Workspace
		if verified.WorkspaceID != nil {
			folder = find(after.Computer, *verified.WorkspaceID)
		}
		if folder == nil || folder.RootIdentity == nil {
			needs := "Verify a folder."
			if folder != nil {
				needs = "Verify " + folder.Label + " again so Farol binds it to the folder you approved."
			}
			after.Step.Reachable, after.Step.Verified, after.Step.NeedsAction = snapshot.ReachUnknown, nil, &needs
			if after.Revision == before.Revision {
				after.Revision++
			}
		}
	}
	return compare(before, after)
}

// revise starts a change of evidence, which moves the generation only if the
// approval it supports changes.
func revise(state State) State {
	state.Revision++
	return state
}

func sameMetadata(a, b *authority.GitMetadata) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// firstPrimary is the first measurement of a primary checkout whose full Git
// history the owner already granted: that grant covers the layout inside the
// root, so it stays.
func firstPrimary(w snapshot.Workspace, observed *authority.GitMetadata) bool {
	inside := strings.TrimSuffix(w.Root, "/") + "/.git"
	return w.GitHistoryApproved != nil && *w.GitHistoryApproved && w.GitMetadata == nil &&
		observed != nil && observed.GitDirectory == inside && observed.CommonDirectory == inside
}
