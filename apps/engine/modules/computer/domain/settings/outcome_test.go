package settings

import (
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

var pair = authority.RootIdentity{
	Device: "1",
	Inode:  "2",
}

// two is a saved Computer with Shell available in the folders "a" and "b".
func two() State {
	folder := func(id string) snapshot.Workspace {
		named := pair
		return snapshot.Workspace{
			WorkspaceID:   id,
			Root:          "/" + id,
			Label:         id,
			Access:        authority.ReadAccess,
			ExcludedPaths: []string{},
			RootIdentity:  &named,
			AccessCheck: &snapshot.AccessCheck{
				BuildID:            "build",
				ComputerGeneration: 3,
				RootIdentity:       named,
			},
		}
	}
	return State{
		Revision: 1,
		Computer: snapshot.Computer{
			ComputerID: "computer",
			Generation: 3,
			Commands:   authority.WorkspaceCommands,
			FilePolicy: authority.RootScopedFiles,
			Workspaces: []snapshot.Workspace{folder("a"), folder("b")},
		},
		Step: snapshot.Readiness{
			Configured: true,
			Reachable:  snapshot.Reachable,
			Verified: &snapshot.Verification{
				ConfigRevision: 3,
				WorkspaceID:    new("a"),
				BuildID:        "build",
			},
		},
	}
}

func set[T any](field *T, value *T) {
	if value != nil {
		*field = *value
	}
}

// apply is what the writer of the settings file does with an answer.
func apply(state State, d Delta) State {
	set(&state.Revision, d.Revision)
	set(&state.Computer.Generation, d.Generation)
	set(&state.Computer.Name, d.Name)
	set(&state.Computer.Commands, d.Commands)
	set(&state.Computer.FilePolicy, d.FilePolicy)
	folders := slices.DeleteFunc(slices.Clone(state.Computer.Workspaces), func(w snapshot.Workspace) bool { return w.WorkspaceID == d.Removed })
	if d.Added != nil {
		folders = append(folders, *d.Added)
	}
	for _, f := range d.Folders {
		i := slices.IndexFunc(folders, func(w snapshot.Workspace) bool { return w.WorkspaceID == f.WorkspaceID })
		set(&folders[i].Access, f.Access)
		set(&folders[i].ExcludedPaths, f.ExcludedPaths)
		if f.GitHistoryApproved != nil {
			folders[i].GitHistoryApproved = f.GitHistoryApproved
		}
		if f.RootIdentity != nil {
			folders[i].RootIdentity = f.RootIdentity
		}
		if f.GitMetadata != nil {
			folders[i].GitMetadata = f.GitMetadata.Value
		}
		if f.AccessCheck != nil {
			folders[i].AccessCheck = f.AccessCheck.Value
		}
	}
	state.Computer.Workspaces = folders
	set(&state.Step.Configured, d.Step.Configured)
	set(&state.Step.Reachable, d.Step.Reachable)
	set(&state.Step.OutcomeUnknown, d.Step.OutcomeUnknown)
	if v := d.Step.Verified; v != nil {
		state.Step.Verified = v.Value
	}
	if v := d.Step.NeedsAction; v != nil {
		state.Step.NeedsAction = v.Value
	}
	if v := d.Step.Unavailable; v != nil {
		state.Step.Unavailable = v.Value
	}
	return state
}

// uncertain is two() after a write in folder "a" whose outcome is unknown.
func uncertain(t *testing.T) State {
	t.Helper()
	delta, err := MarkUnknown(two(), "a")
	state := apply(two(), delta)
	if err != nil || !state.Step.OutcomeUnknown {
		t.Fatal("no mark", err)
	}
	return state
}

// old is a mark as it was saved before: a flag that names no folder.
func old() State {
	state := two()
	state.Step = snapshot.Readiness{
		Configured:     true,
		Reachable:      snapshot.ReachUnknown,
		OutcomeUnknown: true,
	}
	return state
}

func verifyFolder(id string) func(State) (Delta, error) {
	return func(s State) (Delta, error) {
		return Verify(s, VerifyCommand{
			WorkspaceID:  id,
			BuildID:      "build",
			RootIdentity: pair,
			CheckedAt:    "later",
			VerifiedAt:   "later",
		})
	}
}

func remove(id string) func(State) (Delta, error) {
	return func(s State) (Delta, error) { return Remove(s, id) }
}

// ends names the changes after which the mark is gone; keeps names the rest.
var ends = map[string]func(State) (Delta, error){
	"verify the other folder": verifyFolder("b"),
	"verify the same folder":  verifyFolder("a"),
	"remove the other folder": remove("b"),
	"remove the same folder":  remove("a"),
	"add a third folder": func(s State) (Delta, error) {
		return Add(s, AddCommand{
			WorkspaceID:  "c",
			Root:         "/c",
			Home:         "/home/owner",
			Access:       authority.ReadAccess,
			RootIdentity: new(pair),
		})
	},
	"exclude a path": func(s State) (Delta, error) { return Exclude(s, "b", []string{"/b/private"}) },
	"change access":  func(s State) (Delta, error) { return SetAccess(s, "b", authority.WriteAccess) },
	"grant history": func(s State) (Delta, error) {
		s.Step.Verified = &snapshot.Verification{
			ConfigRevision: s.Computer.Generation,
			WorkspaceID:    new("b"),
		}
		return SetHistory(s, "b", true)
	},
	"rename": func(s State) (Delta, error) { return Rename(s, "Studio") },
	"change commands": func(s State) (Delta, error) {
		return SetCommands(s, authority.VerificationCommands)
	},
	"change the file policy": func(s State) (Delta, error) { return SetPolicy(s, "") },
}

var keeps = map[string]func(State) (Delta, error){
	"check the other folder": func(s State) (Delta, error) {
		return Check(s, CheckCommand{
			WorkspaceID:        "b",
			Expected:           s.Evidence(s.Folder("b")),
			ExpectedGeneration: s.Computer.Generation,
			Success:            true,
			RootIdentity:       pair,
			At:                 "later",
		})
	},
	"another unknown write": func(s State) (Delta, error) { return MarkUnknown(s, "b") },
	"drift": func(s State) (Delta, error) {
		folder := s.Computer.Workspaces[1]
		return Withdraw(s, []Observation{{
			WorkspaceID:  "b",
			Root:         folder.Root,
			RootIdentity: *folder.RootIdentity,
			AccessCheck:  folder.AccessCheck,
			Verified:     s.Step.Verified,
		}}, ConnectorRuntime{})
	},
	"reload": func(s State) (Delta, error) { return settle(s, s), nil },
	"reload a verification of an unbound folder": func(s State) (Delta, error) {
		s.Computer.Workspaces = slices.Clone(s.Computer.Workspaces)
		s.Computer.Workspaces[0].RootIdentity = nil
		s.Step.Verified = &snapshot.Verification{WorkspaceID: new("a")}
		return settle(s, s), nil
	},
}

func TestOnlyVerificationAndOwnerChoicesEndAnUnknownOutcome(t *testing.T) {
	for origin, state := range map[string]State{
		"marked for a folder": uncertain(t),
		"old mark":            old(),
	} {
		for marked, table := range map[bool]map[string]func(State) (Delta, error){
			false: ends,
			true:  keeps,
		} {
			for name, change := range table {
				delta, err := change(state)
				if err != nil {
					t.Errorf("%s, %s: %v", origin, name, err)
					continue
				}
				if apply(state, delta).Step.OutcomeUnknown != marked {
					t.Errorf("%s, %s: mark left %v", origin, name, !marked)
				}
			}
		}
	}
}

func shell(state State) bool {
	derived := approval.Derive(state.Computer, state.Step, time.Unix(0, 0))
	return slices.Contains(derived.Approval.Capabilities, authority.Shell)
}

// The mark takes Shell away and a verification returns it, so the approval
// generation moves both times; the mark carries the folder checks with it.
func TestAVerificationReturnsShellAfterAnUnknownOutcome(t *testing.T) {
	if !shell(two()) {
		t.Fatal("the example grants no Shell at all")
	}
	marked := uncertain(t)
	if shell(marked) {
		t.Fatal("Shell over an unknown outcome")
	}
	if marked.Computer.Generation != 4 || marked.Computer.Workspaces[0].AccessCheck.ComputerGeneration != 4 || marked.Computer.Workspaces[1].AccessCheck.ComputerGeneration != 4 {
		t.Fatal("the changed approval kept its generation", marked.Computer)
	}
	// A mark over a folder without Shell approves the same and moves nothing.
	plain := two()
	plain.Computer.Commands = authority.VerificationCommands
	if delta, err := MarkUnknown(plain, "a"); err != nil || delta.Generation != nil {
		t.Fatal("an unchanged approval moved its generation", delta.Generation, err)
	}
	delta, err := verifyFolder("b")(marked)
	after := apply(marked, delta)
	if err != nil || !shell(after) || after.Computer.Generation != 5 || after.Step.Verified.ConfigRevision != 5 || *after.Step.Verified.WorkspaceID != "b" {
		t.Fatal(after.Step, err)
	}
}
