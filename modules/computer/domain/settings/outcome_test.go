package settings

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/domain/approval"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/modules/computer/domain/snapshot"
)

var pair = authority.RootIdentity{Device: "1", Inode: "2"}

// two is a saved Computer with Shell available in the folders "a" and "b".
func two() State {
	folder := func(id string) snapshot.Workspace {
		identity := pair
		return snapshot.Workspace{WorkspaceID: id, Root: "/" + id, Label: id, Access: authority.ReadAccess, ExcludedPaths: []string{}, RootIdentity: &identity,
			AccessCheck: &snapshot.AccessCheck{BuildID: "build", ComputerGeneration: 3, RootIdentity: identity}}
	}
	return State{Revision: 1, Computer: snapshot.Computer{ComputerID: "computer", Generation: 3, Commands: authority.WorkspaceCommands, FilePolicy: authority.RootScopedFiles, Workspaces: []snapshot.Workspace{folder("a"), folder("b")}},
		Step: snapshot.Readiness{Configured: true, Reachable: snapshot.Reachable, Verified: &snapshot.Verification{ConfigRevision: 3, WorkspaceID: new("a"), BuildID: "build"}}}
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
	state.Step = snapshot.Readiness{Configured: true, Reachable: snapshot.ReachUnknown, OutcomeUnknown: true}
	return state
}

func verifyFolder(id string) func(State) (Delta, error) {
	return func(s State) (Delta, error) {
		return Verify(s, VerifyCommand{WorkspaceID: id, BuildID: "build", RootIdentity: pair, CheckedAt: "later", VerifiedAt: "later"})
	}
}

func remove(id string) func(State) (Delta, error) {
	return func(s State) (Delta, error) { return Remove(s, id) }
}

var changes = map[string]func(State) (Delta, error){
	"verify the other folder": verifyFolder("b"),
	"verify the same folder":  verifyFolder("a"),
	"check the other folder": func(s State) (Delta, error) {
		return Check(s, CheckCommand{WorkspaceID: "b", ExpectedGeneration: 3, Success: true, RootIdentity: pair, At: "later"})
	},
	"remove the other folder": remove("b"),
	"remove the same folder":  remove("a"),
	"add a third folder": func(s State) (Delta, error) {
		return Add(s, AddCommand{WorkspaceID: "c", Root: "/c", Home: "/home/owner", Access: authority.ReadAccess, RootIdentity: new(pair)})
	},
	"exclude a path": func(s State) (Delta, error) { return Exclude(s, "b", []string{"/b/private"}) },
	"change access":  func(s State) (Delta, error) { return SetAccess(s, "b", authority.WriteAccess) },
	"grant history": func(s State) (Delta, error) {
		s.Step.Verified = &snapshot.Verification{ConfigRevision: 3, WorkspaceID: new("b")}
		return SetHistory(s, "b", true)
	},
	"rename": func(s State) (Delta, error) { return Rename(s, "Studio") },
	"change commands": func(s State) (Delta, error) {
		return SetCommands(s, authority.VerificationCommands)
	},
	"change the file policy": func(s State) (Delta, error) { return SetPolicy(s, "") },
	"another unknown write":  func(s State) (Delta, error) { return MarkUnknown(s, "b") },
	"drift": func(s State) (Delta, error) {
		folder := s.Computer.Workspaces[1]
		return Withdraw(s, []Observation{{WorkspaceID: "b", Root: folder.Root, RootIdentity: *folder.RootIdentity, AccessCheck: folder.AccessCheck, Verified: s.Step.Verified}}, Connector{})
	},
	"reload": func(s State) (Delta, error) { return Load(s), nil },
	"reload a verification of an unbound folder": func(s State) (Delta, error) {
		s.Computer.Workspaces = slices.Clone(s.Computer.Workspaces)
		s.Computer.Workspaces[0].RootIdentity = nil
		s.Step.Verified = &snapshot.Verification{WorkspaceID: new("a")}
		return Load(s), nil
	},
}

func TestAnUnknownOutcomeSurvivesEveryOtherChange(t *testing.T) {
	for origin, state := range map[string]State{"marked for a folder": uncertain(t), "old mark": old()} {
		for name, change := range changes {
			delta, err := change(state)
			if err != nil {
				t.Errorf("%s, %s: %v", origin, name, err)
				continue
			}
			if !apply(state, delta).Step.OutcomeUnknown {
				t.Errorf("%s: %s dropped the mark", origin, name)
			}
		}
	}
}

func shell(state State) bool {
	derived := approval.Derive(state.Computer, state.Step, time.Unix(0, 0))
	return slices.Contains(derived.Approval.Capabilities, authority.Shell)
}

func TestVerificationDoesNotReturnShellOverAnUnknownOutcome(t *testing.T) {
	if !shell(two()) {
		t.Fatal("the example grants no Shell at all")
	}
	for _, change := range []func(State) (Delta, error){verifyFolder("b"), verifyFolder("a")} {
		state := uncertain(t)
		delta, err := change(state)
		after := apply(state, delta)
		if err != nil || after.Step.Verified == nil || after.Step.Reachable != snapshot.Reachable {
			t.Fatal("access was not verified", after.Step, err)
		}
		if shell(after) || after.Computer.Generation != 3 {
			t.Fatal("verification granted over an unknown outcome", after.Computer.Generation)
		}
	}
}

func TestConfirmationOfTheOriginalOperationClearsTheMarkOnce(t *testing.T) {
	for origin, marked := range map[string]State{"marked for a folder": uncertain(t), "old mark": old()} {
		for _, phase := range []mutation.Phase{mutation.Completed, mutation.Failed} {
			delta, err := Confirm(marked, Reconciled{OperationID: "operation", Phase: phase})
			if err != nil {
				t.Fatal(origin, phase, err)
			}
			want := Delta{Revision: new(marked.Revision + 1), Step: Step{OutcomeUnknown: new(false)}}
			if !reflect.DeepEqual(delta, want) {
				t.Fatalf("%s, %s: %v", origin, phase, spell(delta))
			}
			if again, err := Confirm(apply(marked, delta), Reconciled{OperationID: "operation", Phase: phase}); err != InputInvalid || !reflect.DeepEqual(again, Delta{}) {
				t.Fatalf("%s, %s: confirmed twice: %v %v", origin, phase, spell(again), err)
			}
		}
	}
}

func TestConfirmNeedsAMarkAndAKnownOutcome(t *testing.T) {
	for name, c := range map[string]struct {
		state    State
		original Reconciled
	}{
		"no mark":             {two(), Reconciled{OperationID: "operation", Phase: mutation.Completed}},
		"no operation":        {uncertain(t), Reconciled{Phase: mutation.Completed}},
		"no outcome":          {uncertain(t), Reconciled{OperationID: "operation"}},
		"still prepared":      {uncertain(t), Reconciled{OperationID: "operation", Phase: mutation.Prepared}},
		"still unknown":       {uncertain(t), Reconciled{OperationID: "operation", Phase: mutation.OutcomeUnknown}},
		"nothing but a claim": {old(), Reconciled{}},
	} {
		if delta, err := Confirm(c.state, c.original); err != InputInvalid || !reflect.DeepEqual(delta, Delta{}) {
			t.Error(name, spell(delta), err)
		}
	}
}

// Confirmation restores what the folder's own verification supports, so the
// approval generation moves and carries that evidence with it.
func TestConfirmationReturnsShellForTheVerifiedFolder(t *testing.T) {
	marked := uncertain(t)
	verified, err := verifyFolder("b")(marked)
	if err != nil {
		t.Fatal(err)
	}
	state := apply(marked, verified)
	confirmed, err := Confirm(state, Reconciled{OperationID: "operation", Phase: mutation.Completed})
	if err != nil {
		t.Fatal(err)
	}
	after := apply(state, confirmed)
	if !shell(after) || after.Computer.Generation != 4 || after.Step.Verified.ConfigRevision != 4 || *after.Step.Verified.WorkspaceID != "b" {
		t.Fatal(spell(confirmed))
	}
}

func operation(id string) Operation {
	return Operation{OperationID: id, WorkspaceID: "a", RelativePath: "note.md", BeforeSHA256: "before", ComputerGeneration: 3}
}

// A is confirmed, B becomes unknown, and A's confirmation arrives again: with
// B open the late one must not clear B's mark.
func TestALateConfirmationOfAnEarlierOperationKeepsTheMark(t *testing.T) {
	marked := uncertain(t)
	first := Settlement{Original: operation("a"), Open: []Operation{operation("a")}, Revision: marked.Revision, Phase: mutation.Completed, Durable: true}
	delta, err := Reconcile(marked, first)
	cleared := apply(marked, delta)
	if err != nil || cleared.Step.OutcomeUnknown {
		t.Fatal("the original was not confirmed", err)
	}
	next, err := MarkUnknown(cleared, "b")
	later := apply(cleared, next)
	if err != nil {
		t.Fatal(err)
	}
	for name, late := range map[string]Settlement{
		"as it was sent":          first,
		"over the new revision":   {Original: first.Original, Open: []Operation{operation("b")}, Revision: later.Revision, Phase: first.Phase, Durable: true},
		"over the old open list":  {Original: first.Original, Open: first.Open, Revision: first.Revision, Phase: first.Phase, Durable: true},
		"beside the open later B": {Original: first.Original, Open: []Operation{operation("a"), operation("b")}, Revision: later.Revision, Phase: first.Phase, Durable: true},
	} {
		delta, err := Reconcile(later, late)
		if apply(later, delta).Step.OutcomeUnknown != true || name != "beside the open later B" && err != InputInvalid {
			t.Error(name, spell(delta), err)
		}
	}
}

func TestReconcileNeedsTheExactBindingAndADurableFinalOutcome(t *testing.T) {
	marked := uncertain(t)
	good := Settlement{Original: operation("a"), Open: []Operation{operation("a")}, Revision: marked.Revision, Phase: mutation.Failed, Durable: true}
	if delta, err := Reconcile(marked, good); err != nil || apply(marked, delta).Step.OutcomeUnknown {
		t.Fatal("the exact failed operation was not confirmed", err)
	}
	for name, change := range map[string]func(*Settlement){
		"only in memory":     func(s *Settlement) { s.Durable = false },
		"another revision":   func(s *Settlement) { s.Revision++ },
		"another path":       func(s *Settlement) { s.Original.RelativePath = "other.md" },
		"another digest":     func(s *Settlement) { s.Original.BeforeSHA256 = "other" },
		"another generation": func(s *Settlement) { s.Original.ComputerGeneration++ },
		"nothing open":       func(s *Settlement) { s.Open = nil },
		"still unknown":      func(s *Settlement) { s.Phase = mutation.OutcomeUnknown },
	} {
		asked := good
		change(&asked)
		if delta, err := Reconcile(marked, asked); err != InputInvalid || !reflect.DeepEqual(delta, Delta{}) {
			t.Error(name, spell(delta), err)
		}
	}
}
