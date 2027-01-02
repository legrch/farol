package settings

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/tests/support/documentfixture"
)

// object reads one JSON object.
func object(t *testing.T, text string) *document.Object {
	t.Helper()
	value, err := document.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	out, _ := value.(*document.Object)
	return out
}

func TestPatchedAppliesAnAnswerOfARule(t *testing.T) {
	d := documentfixture.Rich(t)
	if same, err := Patched(d, document.New()); err != nil || same != d {
		t.Fatal("an empty answer changed the document", err)
	}
	next, err := Patched(d, object(t, `{"revision":11,"name":"Desk",
		"added":{"workspaceId":"00000000-0000-4000-8000-000000000003","root":"/b","label":"B","access":"read","excludedPaths":[],"accessCheck":null},
		"folders":[{"workspaceId":"`+documentfixture.Folder+`","access":"read","gitMetadata":null}],
		"connector":{"chatgptApp":null},"dropRuntime":true}`))
	if err != nil {
		t.Fatal(err)
	}
	first, _ := next.List("computer.workspaces")[0].(*document.Object)
	added, _ := next.List("computer.workspaces")[1].(*document.Object)
	_, metadata := first.Member("gitMetadata")
	_, checked := added.Member("accessCheck")
	_, app := next.At("connectors.secureMcp").Member("chatgptApp")
	if next.Count("revision") != 11 || next.Text("computer.name") != "Desk" || first.Text("access") != "read" ||
		metadata || checked || app || next.Get("connectors.secureMcp.runtime") != nil || d.Text("computer.name") != "This Mac" {
		t.Fatalf("%s", document.Compact(next))
	}
	next, err = Patched(d, object(t, `{"removed":"`+documentfixture.Folder+`"}`))
	if err != nil || len(next.List("computer.workspaces")) != 0 {
		t.Fatal(err)
	}
}

func TestPatchedRefusesAnAnswerForAnotherDocument(t *testing.T) {
	d := documentfixture.Rich(t)
	for text, want := range map[string]error{
		`{"revision":12}`:                   domain.ErrSettingsInput,
		`{"removed":"x"}`:                   domain.ErrFolderMissing,
		`{"folders":[{"workspaceId":"x"}]}`: domain.ErrFolderMissing,
	} {
		if _, err := Patched(d, object(t, text)); !errors.Is(err, want) {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestFactsLeaveOutWhatHasItsOwnOwner(t *testing.T) {
	d := documentfixture.Rich(t)
	facts := Facts(d)
	_, pending := facts.At("computer").Member("pendingEdit")
	if pending || facts.Count("revision") != 10 || facts.Text("step.verified.workspaceId") != documentfixture.Folder ||
		facts.Text("connector.tunnelId") != "tunnel_fixture" || facts.At("connect") == nil {
		t.Fatalf("%s", document.Compact(facts))
	}
}

func TestARecordedRuleChangesOnlyWhatItAnswers(t *testing.T) {
	before := documentfixture.Rich(t)
	held, err := Held(before)
	if err != nil || held.Revision != 10 || held.Connector.Generation != 3 {
		t.Fatal(held.Revision, err)
	}
	unchanged, err := Recorded(func(connector.Settings) (connector.Delta, error) { return connector.Delta{}, nil })(before)
	if err != nil || unchanged != before {
		t.Fatal("an unchanged rule answers the same document", err)
	}
	next, err := Recorded(connector.BeginCredential)(before)
	if err != nil || next.Count("connectors.secureMcp.generation") != 4 || !next.Flag("setup.connect.outcomeUnknown") {
		t.Fatal(err)
	}
	if _, err = Recorded(connector.BeginCredential)(next); !errors.Is(err, domain.ErrConnectorUnknown) {
		t.Fatal(err)
	}
}

func TestReadAnswersWhatTheRulesSee(t *testing.T) {
	state, err := Read(documentfixture.Rich(t))
	if err != nil {
		t.Fatal(err)
	}
	if state.Revision != 10 || state.Computer.Generation != 4 || len(state.Computer.Workspaces) != 1 {
		t.Fatalf("%+v", state)
	}
	w := state.Computer.Workspaces[0]
	if w.Root != documentfixture.Root || w.RootIdentity == nil || w.RootIdentity.Inode != "11" || w.AccessCheck == nil || w.GitMetadata == nil {
		t.Fatalf("%+v", w)
	}
}

func TestARuledChangeIsWrittenIntoTheDocument(t *testing.T) {
	before := documentfixture.Rich(t)
	next, err := Ruled(func(s State) (Delta, error) { return Remove(s, documentfixture.Folder) })(before)
	if err != nil {
		t.Fatal(err)
	}
	if len(next.List("computer.workspaces")) != 0 || next.Count("computer.generation") != 5 || next.Count("revision") != 11 {
		t.Fatal(string(document.Compact(next)))
	}
	same, err := Ruled(func(State) (Delta, error) { return Delta{}, nil })(before)
	if err != nil || same != before {
		t.Fatal("an empty delta changed the document", err)
	}
	if _, err := Ruled(func(s State) (Delta, error) { return Remove(s, "absent") })(before); !errors.Is(err, domain.ErrFolderMissing) {
		t.Fatal(err)
	}
}

func TestAWithdrawalReadsTheConnectorOfTheDocumentItChanges(t *testing.T) {
	before := documentfixture.Rich(t)
	state, err := Read(before)
	if err != nil {
		t.Fatal(err)
	}
	w := state.Computer.Workspaces[0]
	gone := []Observation{{
		WorkspaceID:  w.WorkspaceID,
		Root:         w.Root,
		RootIdentity: *w.RootIdentity,
		AccessCheck:  w.AccessCheck,
		Verified:     state.Step.Verified,
	}}
	next, err := Withdrawal(gone)(before)
	if err != nil {
		t.Fatal(err)
	}
	kept, _ := next.List("computer.workspaces")[0].(*document.Object)
	if next.Get("connectors.secureMcp.runtime") != nil || kept.Get("accessCheck") != nil || next.Get("setup.computer.verified") != nil {
		t.Fatal("the authority of a gone folder was kept", string(document.Compact(next)))
	}
	unknown := before.With("connectors.secureMcp.runtime.state", "outcome_unknown")
	if _, err := Withdrawal(gone)(unknown); !errors.Is(err, domain.ErrSettingsConnectorUnknown) {
		t.Fatal(err)
	}
}

func TestNoDocumentIsNotShown(t *testing.T) {
	if _, shown := Shown(nil); shown {
		t.Fatal("shown")
	}
	if _, shown := Shown(document.New()); !shown {
		t.Fatal("not shown")
	}
}

func TestASupersededDocumentMovesItsRevision(t *testing.T) {
	d := document.New().With("revision", 4.0)
	renamed := d.With("computer.name", "Desk")
	for name, row := range map[string]struct {
		change   Change
		revision uint64
		leaves   bool
		err      error
	}{
		"nothing":        {func(d *document.Object) (*document.Object, error) { return d, nil }, 5, true, nil},
		"its own change": {func(*document.Object) (*document.Object, error) { return renamed, nil }, 4, false, nil},
		"refused":        {func(*document.Object) (*document.Object, error) { return nil, domain.ErrSettingsInput }, 0, false, domain.ErrSettingsInput},
	} {
		got, err := Superseding(row.change)(d)
		if err != row.err || err == nil && got.Count("revision") != row.revision || Leaves(d, row.change) != row.leaves {
			t.Error(name, err)
		}
	}
}

func TestWhatAnEngineBeforeLeftIsClassified(t *testing.T) {
	d := documentfixture.Rich(t)
	to := func(next *document.Object, err error) Change {
		return func(*document.Object) (*document.Object, error) { return next, err }
	}
	for name, row := range map[string]struct {
		change  Change
		takes   bool
		unknown bool
	}{
		"nothing":           {to(d, nil), false, false},
		"something":         {to(documentfixture.Refolded(d, "access", "read"), nil), true, false},
		"a missing folder":  {to(nil, domain.ErrFolderMissing), false, false},
		"an incompatible":   {to(nil, domain.ErrHostIncompatible), false, false},
		"a moved authority": {to(nil, domain.ErrAuthorityMoved), false, false},
		"any other":         {to(nil, domain.ErrSettingsInput), false, true},
	} {
		candidate, takes, unknown := Inherited(d, row.change)
		if takes != row.takes || unknown != row.unknown || takes && candidate == nil {
			t.Error(name, takes, unknown)
		}
	}
}
