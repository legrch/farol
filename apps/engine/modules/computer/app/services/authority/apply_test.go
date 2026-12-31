package authority

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func asks(t *testing.T, s *Service, command ApplyCommand) *ApplyResult {
	t.Helper()
	result, err := s.Apply(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// renaming is the owner's rename with its change of the settings.
func renaming() ApplyCommand {
	return ApplyCommand{Command: `{"kind":"computer.rename"}`, Change: &authority.Change{Kind: "rename", Now: "n", Input: []byte(`{"name":"a"}`)}}
}

func adding() ApplyCommand {
	return ApplyCommand{Command: `{"kind":"computer.add-workspace","selectionId":"s","access":"read"}`, Add: &authority.Addition{SelectionID: "s", Access: "read"}}
}

func verifying() ApplyCommand {
	revision := uint64(7)
	return ApplyCommand{Command: `{"kind":"computer.verify-workspace","workspaceId":"w","expectedRevision":7}`,
		Verify: &authority.Verification{WorkspaceID: "w", Revision: &revision}}
}

func TestACommandCarriesWhatItsOwnersSaid(t *testing.T) {
	s, w := open(t)
	if lost := asks(t, s, renaming()); lost.Status != Unknown || lost.Code != "LOST" || lost.ConnectorStopped || !slices.Equal(w.commanded, []bool{false, true}) {
		t.Fatalf("%+v %v", lost, w.commanded)
	}
	added := asks(t, s, adding())
	if added.Status != Done || added.WorkspaceID != "folder" || added.Revision != 7 || added.Verified != nil || w.added[0].SelectionID != "s" || w.added[0].Access != "read" {
		t.Fatalf("%+v %+v", added, w.added)
	}
	verified := asks(t, s, verifying())
	if verified.Status != Done || verified.WorkspaceID != "" || verified.Verified == nil || !verified.Verified.WritableByOthers ||
		verified.Verified.Drift != "same" || *w.verified[0].Revision != 7 {
		t.Fatalf("%+v %+v", verified, w.verified)
	}
	// A drain says what it stopped, whatever became of the change.
	w.running = true
	drained := asks(t, s, ApplyCommand{Command: writable,
		Change: &authority.Change{Kind: "access", Input: []byte(`{"workspaceId":"00000000-0000-4000-8000-000000000001","access":"write"}`)}})
	if drained.Status != Unknown || drained.Code != "LOST" || !drained.ConnectorStopped || !drained.SettingsStopped {
		t.Fatalf("%+v", drained)
	}
	w.running = false
	held, ok := reservationOf(s).HoldStart(context.Background())
	if !ok {
		t.Fatal("start refused")
	}
	defer held()
	if refused := asks(t, s, renaming()); refused.Status != Refused || refused.Code != codeTransition || refused.HeldBy != capability.HolderStart {
		t.Fatalf("%+v", refused)
	}
}

// The folders' owner is told the facts as the change is made. Only a verification
// has another at the connector's slot, for an approval holds it itself.
func TestTheFactsOfAFolderCommandAreReadAsItIsMade(t *testing.T) {
	s, w := open(t)
	late := func() { w.editing, w.busy = true, true }
	for _, row := range []struct {
		command    ApplyCommand
		connecting bool
	}{{adding(), false}, {verifying(), true}} {
		w.editing, w.busy, w.facts = false, false, nil
		w.on["confirm"] = late
		if got := asks(t, s, row.command); got.Status != Done {
			t.Fatal(got.Status, got.Code)
		}
		if want := (rules.Facts{Editing: true, Connecting: row.connecting}); len(w.facts) != 1 || w.facts[0] != want {
			t.Fatalf("%+v", w.facts)
		}
	}
	// Without anybody at the slot a verification finds it free.
	w.editing, w.busy, w.facts = false, false, nil
	if asks(t, s, verifying()); w.facts[0] != (rules.Facts{}) {
		t.Fatalf("%+v", w.facts)
	}
}

// A change of the settings is announced by the one who knows it, and no other.
func TestOnlyAChangeOfTheSettingsIsAnnounced(t *testing.T) {
	s, w := open(t)
	asks(t, s, adding())
	asks(t, s, verifying())
	if len(w.announced) != 0 {
		t.Fatal(w.announced)
	}
	w.failures["confirm"] = true
	if got := asks(t, s, renaming()); got.Status != Unknown || !slices.Equal(w.announced, []string{"rename", "retracted"}) {
		t.Fatal(got.Status, w.announced)
	}
}

// Only what the owner writes himself carries his mark, as it is announced and as it
// is made.
func TestOnlyTheOwnersWriteCarriesHisMark(t *testing.T) {
	for name, row := range map[string]struct {
		command ApplyCommand
		marked  []string
	}{
		"a rename":       {renaming(), []string{"announce rename", "apply rename"}},
		"an approval":    {adding(), []string{"add"}},
		"a verification": {verifying(), nil},
	} {
		s, w := open(t)
		asks(t, s, row.command)
		if !slices.Equal(w.marked, row.marked) || len(w.commanded) != 2 {
			t.Error(name, w.marked, w.commanded)
		}
	}
}

func TestAChangeReachesTheOwnerOfTheSettingsAsAsked(t *testing.T) {
	s, w := open(t)
	command, revision := renaming(), uint64(7)
	command.Change.Revision = &revision
	asks(t, s, command)
	if len(w.changes) != 1 || w.changes[0].Kind != "rename" || w.changes[0].Now != "n" || *w.changes[0].Revision != 7 || string(w.changes[0].Input) != `{"name":"a"}` {
		t.Fatalf("%+v", w.changes)
	}
}

// A folder command and what is asked beside it name the same folder, right and
// revision, and each says what the other leaves out.
func TestAFolderCommandIsMadeAsItsCommandNamesIt(t *testing.T) {
	picked, seven, eight, none := &authority.Picked{Answer: "picked"}, uint64(7), uint64(8), uint64(0)
	add := func(members string, add authority.Addition) ApplyCommand {
		return ApplyCommand{Command: `{"kind":"computer.add-workspace"` + members + `}`, Add: &add}
	}
	verify := func(members string, verify authority.Verification) ApplyCommand {
		verify.WorkspaceID = "w"
		return ApplyCommand{Command: `{"kind":"computer.verify-workspace","workspaceId":"w"` + members + `}`, Verify: &verify}
	}
	s, w := open(t)
	for _, row := range []struct {
		command ApplyCommand
		made    bool
	}{
		{add(`,"selectionId":"s"`, authority.Addition{SelectionID: "s"}), true},
		{add(`,"access":"write"`, authority.Addition{Picked: picked, Access: "write"}), true},
		// Reading is what an approval gives where it names no right.
		{add(``, authority.Addition{Picked: picked, Access: "read"}), true},
		{add(`,"access":"read"`, authority.Addition{Picked: picked}), true},
		{add(`,"selectionId":"s"`, authority.Addition{SelectionID: "other"}), false},
		{add(`,"selectionId":"s"`, authority.Addition{Picked: picked}), false},
		{add(`,"selectionId":"s"`, authority.Addition{SelectionID: "s", Picked: picked}), false},
		{add(``, authority.Addition{SelectionID: "s"}), false},
		{add(``, authority.Addition{}), false},
		{add(``, authority.Addition{Picked: picked, Access: "write"}), false},
		{add(`,"access":"write"`, authority.Addition{Picked: picked}), false},
		{verify(``, authority.Verification{Runtime: "r"}), true},
		{verify(`,"checkId":"c","expectedRevision":7`, authority.Verification{CheckID: "c", Revision: &seven}), true},
		{verify(`,"checkId":"c"`, authority.Verification{}), false},
		{verify(`,"checkId":"c"`, authority.Verification{CheckID: "d"}), false},
		{verify(``, authority.Verification{CheckID: "c"}), false},
		{verify(`,"expectedRevision":7`, authority.Verification{}), false},
		{verify(`,"expectedRevision":7`, authority.Verification{Revision: &eight}), false},
		{verify(`,"expectedRevision":"7"`, authority.Verification{Revision: &none}), false},
		{verify(``, authority.Verification{Revision: &seven}), false},
		{verify(`,"confirms":{}`, authority.Verification{}), false},
		{verify(``, authority.Verification{Confirms: &authority.RootIdentity{}}), false},
	} {
		w.commanded, w.added, w.verified = nil, nil, nil
		got := asks(t, s, row.command)
		if row.made {
			if got.Status != Done || len(w.added)+len(w.verified) != 1 {
				t.Error(row.command.Command, got.Status, got.Code)
			}
			continue
		}
		if got.Status != Refused || got.Code != codeInput || w.commanded != nil || w.added != nil || w.verified != nil {
			t.Error(row.command.Command, got.Status, got.Code)
		}
	}
}

func TestAChangeThatIsNotItsCommandAsksNobody(t *testing.T) {
	change := func(command, kind, input string) ApplyCommand {
		return ApplyCommand{Command: command, Change: &authority.Change{Kind: kind, Now: "n", Input: []byte(input)}}
	}
	both := adding()
	both.Verify = verifying().Verify
	s, w := open(t)
	for _, command := range []ApplyCommand{
		{Command: `{"kind":"computer.add-workspace","access":"read"}`, Add: &authority.Addition{Access: "write"}},
		{Command: `{"kind":"computer.rename"}`, Add: &authority.Addition{}},
		{Command: `{"kind":"computer.verify-workspace","workspaceId":"w"}`, Verify: &authority.Verification{WorkspaceID: "v"}},
		change(`{"kind":"computer.update-git-history","workspaceId":"w","approved":false}`, "history", `{"workspaceId":"w","approved":true}`),
		change(`{"kind":"computer.update-commands"}`, "commands", `{"commands":"verification"}`),
		change(`{"kind":"computer.update-git-history","workspaceId":"w"}`, "history", `{"workspaceId":"w","approved":false}`),
		change(`{`, "rename", `{}`),
		change(`["computer.rename"]`, "rename", `{}`),
		change(`{"kind":"computer.rename"}`, "rename", `[`),
		change(`{"kind":"computer.rename"}`, "access", `{}`),
		change(`{"kind":"computer.rename"}`, "rename", `{"name":"none"}`),
		{Command: `{"kind":"computer.rename"}`},
		both,
	} {
		// An unreadable one is told as such also while a desktop quits.
		for _, w.closed = range []bool{false, true} {
			if got := asks(t, s, command); got.Status != Refused || got.Code != codeInput {
				t.Fatal(command.Command, got.Status, got.Code)
			}
		}
	}
	w.closed = true
	if closed := asks(t, s, renaming()); closed.Status != Refused || closed.Code != codeTransition ||
		w.commanded != nil || w.added != nil || w.verified != nil || w.asked != nil || w.announced != nil {
		t.Fatal(closed.Status, closed.Code, w.commanded, w.asked)
	}
}

// The end of a command is told also where its change failed, and nothing that a
// failed owner of the folders said is answered.
func TestACommandWhoseChangeFailsIsUnknownAndOver(t *testing.T) {
	for _, command := range []ApplyCommand{renaming(), adding(), verifying()} {
		s, w := open(t)
		w.fails = errPort
		got := asks(t, s, command)
		if got.Status != Unknown || got.Code != codeWrite || got.WorkspaceID != "" || got.Verified != nil || !slices.Equal(w.commanded, []bool{false, true}) {
			t.Fatalf("%s: %+v %v", command.Command, got, w.commanded)
		}
	}
}
