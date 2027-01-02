package settings

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Folders are bound by path: a saved device and inode pair is evidence, never
// rewritten once bound, and only an unbound folder takes a measurement. The
// times, identities and IDs here were measured and parsed by the caller.

// CheckCommand records one folder access check.
type CheckCommand struct {
	WorkspaceID        string
	ExpectedGeneration uint64
	Expected           *Observation
	BuildID            string
	CheckID            string
	RootIdentity       authority.RootIdentity
	Success            bool
	WritableByOthers   bool
	At                 string
}

// Check rebuilds the folder's check, never merging it: a failed check leaves
// none.
func Check(state State, cmd CheckCommand) (Delta, error) {
	current := state.Folder(cmd.WorkspaceID)
	if current == nil {
		return Delta{}, domain.ErrFolderMissing
	}
	if state.Computer.Generation != cmd.ExpectedGeneration || !cmd.Expected.matches(current) {
		return Delta{}, domain.ErrRootChanged
	}
	updated := *current
	updated.AccessCheck = nil
	if cmd.Success {
		updated = folder.WithCheck(updated, snapshot.AccessCheck{
			CheckID:            cmd.CheckID,
			ComputerGeneration: cmd.ExpectedGeneration,
			BuildID:            cmd.BuildID,
			VerifiedAt:         cmd.At,
			RootIdentity:       cmd.RootIdentity,
			WritableByOthers:   cmd.WritableByOthers,
		})
	}
	next := replace(revise(state), updated)
	delta := settle(state, advance(state, next))
	// A missing member inherits legacy verification. Only an explicit null
	// withdraws it when the typed check was already nil.
	if !cmd.Success && current.AccessCheck == nil {
		delta.Folders = append(delta.Folders, Folder{
			WorkspaceID: current.WorkspaceID,
			AccessCheck: &Next[snapshot.AccessCheck]{Value: nil},
		})
	}
	return delta, nil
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
func bindable(computer snapshot.Computer, workspace *snapshot.Workspace) error {
	if workspace.RootIdentity != nil {
		return nil
	}
	served, excluded := 0, len(workspace.ExcludedPaths)
	for _, w := range computer.Workspaces {
		if w.RootIdentity != nil {
			served, excluded = served+1, excluded+len(w.ExcludedPaths)
		}
	}
	switch {
	case served >= authority.ApprovedWorkspaces:
		return domain.ErrFoldersFull
	case len(workspace.ExcludedPaths) > 0 && excluded > authority.ApprovedExclusions:
		return domain.ErrSettingsInput
	}
	return nil
}

// Bind records the measurement. It is not a successful check, so the folder's
// last check is withdrawn.
func Bind(state State, cmd BindCommand) (Delta, error) {
	current := state.Folder(cmd.WorkspaceID)
	if current == nil {
		return Delta{}, domain.ErrFolderMissing
	}
	if state.Revision != cmd.ExpectedRevision || current.Root != cmd.ExpectedRoot || current.RootIdentity != nil {
		return Delta{}, domain.ErrRootChanged
	}
	if err := bindable(state.Computer, current); err != nil {
		return Delta{}, err
	}
	updated := *current
	updated.RootIdentity, updated.AccessCheck = new(cmd.RootIdentity), nil
	next := replace(revise(state), updated)
	return settle(state, advance(state, next)), nil
}

// VerifyCommand records the owner's verification of a folder. The desktop reads
// its clock twice, so the folder check and the step keep their own times.
type VerifyCommand struct {
	WorkspaceID        string
	Profile            string
	RuntimeGeneration  string
	BuildID            string
	Protocol           string
	CheckID            string
	CheckedAt          string
	VerifiedAt         string
	RootIdentity       authority.RootIdentity
	WritableByOthers   bool
	GitMetadata        *Next[authority.GitMetadata] // nil: not measured; a nil Value: inside the root
	ExpectedGeneration *uint64
	ExpectedRoot       *string
	// Unmarked says that the check began while no unknown file effect was marked,
	// so that it says nothing about one marked since.
	Unmarked bool
}

// Verify binds an unbound folder, records its check and the Computer step's
// verification, and approves exactly the Git metadata that was observed.
// Changed metadata withdraws the Git history grant. A verification ends the mark
// of an unknown file effect.
func Verify(state State, cmd VerifyCommand) (Delta, error) {
	current := state.Folder(cmd.WorkspaceID)
	if current == nil {
		return Delta{}, domain.ErrFolderMissing
	}
	if cmd.Unmarked && state.Step.OutcomeUnknown {
		return Delta{}, domain.ErrCheckOutdated
	}
	if cmd.ExpectedGeneration != nil && state.Computer.Generation != *cmd.ExpectedGeneration ||
		cmd.ExpectedRoot != nil && current.Root != *cmd.ExpectedRoot {
		return Delta{}, domain.ErrRootChanged
	}
	if err := bindable(state.Computer, current); err != nil {
		return Delta{}, err
	}
	updated := folder.WithCheck(*current, snapshot.AccessCheck{
		CheckID:            cmd.CheckID,
		ComputerGeneration: state.Computer.Generation,
		BuildID:            cmd.BuildID,
		VerifiedAt:         cmd.CheckedAt,
		RootIdentity:       cmd.RootIdentity,
		WritableByOthers:   cmd.WritableByOthers,
	})
	if observed := cmd.GitMetadata; observed != nil {
		// An existing grant already covers the first measurement of .git inside the root.
		covered := current.GitHistoryApproved != nil && *current.GitHistoryApproved &&
			current.GitMetadata == nil && folder.Primary(current.Root, observed.Value)
		if !covered && !folder.SameLayout(current.GitMetadata, observed.Value) {
			updated.GitHistoryApproved = new(false)
		}
		updated.GitMetadata = copied(observed.Value)
	}
	next := replace(revise(state), updated)
	workspaceID := cmd.WorkspaceID
	next.Step = snapshot.Readiness{
		Configured: true,
		Reachable:  snapshot.Reachable,
		Verified: &snapshot.Verification{
			Profile:           cmd.Profile,
			ConfigRevision:    state.Computer.Generation,
			WorkspaceID:       &workspaceID,
			RuntimeGeneration: cmd.RuntimeGeneration,
			BuildID:           cmd.BuildID,
			Protocol:          cmd.Protocol,
			VerifiedAt:        cmd.VerifiedAt,
		},
	}
	return settle(state, advance(state, next)), nil
}

// boundStep checks the binding of a saved verification. A missing folder
// or a path alone cannot support it. An unknown file effect stays marked.
func (s State) boundStep() snapshot.Readiness {
	step := s.Step
	var settingsFolder *snapshot.Workspace
	if v := step.Verified; v != nil && v.WorkspaceID != nil {
		settingsFolder = s.Folder(*v.WorkspaceID)
	}
	if settingsFolder != nil && settingsFolder.RootIdentity != nil {
		return step
	}
	needs := "Verify a folder."
	if settingsFolder != nil {
		needs = "Verify " + settingsFolder.Label + " again so Farol binds it to the folder you approved."
	}
	step.Reachable, step.Verified, step.NeedsAction = snapshot.ReachUnknown, nil, &needs
	return step
}

// settle ends every change. Only a change that has not already revised the
// settings needs a revision for the withdrawal itself.
func settle(before, after State) Delta {
	if after.Step.Verified != nil {
		after.Step = after.boundStep()
		if after.Step.Verified == nil && after.Revision == before.Revision {
			after.Revision++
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
