package settings

import (
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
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

// emptied holds the sections a connector rule writes into, with nothing saved in
// them, so that every written member appears in the order it was written.
const emptied = `{"revision":6,"computer":{},"setup":{"computer":{},"connect":null},"connectors":{"secureMcp":{}}}`

const everyMember = `{"revision":7,"computer":{},"setup":{"computer":{},"connect":null},"connectors":{"secureMcp":{"generation":8,"tunnelId":"tunnel","tunnelClient":{"executablePath":"/c","executableSha256":"sha","version":"v","protocol":"p","verifiedAt":"t"},"credential":"stored","chatgptApp":{"name":"app","tunnelId":"tunnel","connectorGeneration":8},"runtime":{"state":"ready","runtimeGeneration":"r","computerGeneration":4,"buildId":"b","connectorGeneration":8,"observedAt":"o"},"confirmed":{"tunnelId":"tunnel","connectorGeneration":8,"confirmedAt":"c"}}}}`

// everyChange sets every field a connector rule can answer.
func everyChange() connector.Delta {
	revision, generation, credential := uint64(7), uint64(8), connector.CredentialStored
	tunnel, action, unavailable := "tunnel", "act <&>", "gone"
	return connector.Delta{
		Revision: &revision,
		Connector: &connector.ConnectorDelta{
			Generation: &generation,
			TunnelID:   &connector.Next[string]{Value: &tunnel},
			TunnelClient: &connector.Next[connector.TunnelClient]{Value: &connector.TunnelClient{
				ClientSelection: connector.ClientSelection{
					ExecutablePath:   "/c",
					ExecutableSHA256: "sha",
					Version:          "v",
					Protocol:         "p",
				},
				VerifiedAt: "t",
			}},
			Credential: &credential,
			ChatGPTApp: &connector.Next[connector.AppSelection]{Value: &connector.AppSelection{
				Name:                "app",
				TunnelID:            "tunnel",
				ConnectorGeneration: 8,
			}},
			Runtime: &connector.Next[connector.Runtime]{Value: &connector.Runtime{
				RuntimeObservation: connector.RuntimeObservation{
					State:              connector.RuntimeReady,
					RuntimeGeneration:  "r",
					ComputerGeneration: 4,
					BuildID:            "b",
				},
				ConnectorGeneration: 8,
				ObservedAt:          "o",
			}},
			Confirmation: &connector.Next[connector.Confirmation]{Value: &connector.Confirmation{
				TunnelID:            "tunnel",
				ConnectorGeneration: 8,
				ConfirmedAt:         "c",
			}},
		},
		Connect: &connector.Readiness{
			Visited:        true,
			Skipped:        true,
			Configured:     true,
			Reachable:      snapshot.Reachable,
			NeedsAction:    &action,
			Unavailable:    &unavailable,
			OutcomeUnknown: true,
			Recovery:       "recover",
		},
	}
}

func TestAConnectorAnswerIsSavedInItsBytes(t *testing.T) {
	cleared := connector.Delta{Connector: &connector.ConnectorDelta{
		TunnelID:     &connector.Next[string]{},
		TunnelClient: &connector.Next[connector.TunnelClient]{},
		ChatGPTApp:   &connector.Next[connector.AppSelection]{},
		Runtime:      &connector.Next[connector.Runtime]{},
		Confirmation: &connector.Next[connector.Confirmation]{},
	}}
	zero, none := uint64(0), connector.Credential("")
	text := ""
	zeros := connector.Delta{
		Connector: &connector.ConnectorDelta{
			Generation:   &zero,
			TunnelID:     &connector.Next[string]{Value: &text},
			TunnelClient: &connector.Next[connector.TunnelClient]{Value: &connector.TunnelClient{}},
			Credential:   &none,
			ChatGPTApp:   &connector.Next[connector.AppSelection]{Value: &connector.AppSelection{}},
			Runtime:      &connector.Next[connector.Runtime]{Value: &connector.Runtime{}},
			Confirmation: &connector.Next[connector.Confirmation]{Value: &connector.Confirmation{}},
		},
		Connect: &connector.Readiness{},
	}
	for _, row := range []struct {
		name   string
		before string
		delta  connector.Delta
		want   string
	}{
		{"every field", emptied, everyChange(), `{"revision":7,"computer":{"workspaces":[]},"setup":{"computer":{},"connect":{"visited":true,"skipped":true,"configured":true,"reachable":"reachable","needsAction":"act <&>","unavailable":"gone","outcomeUnknown":true,"recovery":"recover"}},"connectors":{"secureMcp":{"generation":8,"tunnelId":"tunnel","tunnelClient":{"executablePath":"/c","executableSha256":"sha","version":"v","protocol":"p","verifiedAt":"t"},"credential":"stored","chatgptApp":{"name":"app","tunnelId":"tunnel","connectorGeneration":8},"runtime":{"state":"ready","runtimeGeneration":"r","computerGeneration":4,"buildId":"b","connectorGeneration":8,"observedAt":"o"},"confirmed":{"tunnelId":"tunnel","connectorGeneration":8,"confirmedAt":"c"}}}}`},
		{"zero values", emptied, zeros, `{"revision":6,"computer":{"workspaces":[]},"setup":{"computer":{},"connect":{"visited":false,"skipped":false,"configured":false,"reachable":"","needsAction":null,"unavailable":null,"outcomeUnknown":false}},"connectors":{"secureMcp":{"generation":0,"tunnelId":"","tunnelClient":{"executablePath":"","executableSha256":"","version":"","protocol":"","verifiedAt":""},"credential":"","chatgptApp":{"name":"","tunnelId":"","connectorGeneration":0},"runtime":{"state":"","runtimeGeneration":"","computerGeneration":0,"buildId":"","connectorGeneration":0,"observedAt":""},"confirmed":{"tunnelId":"","connectorGeneration":0,"confirmedAt":""}}}}`},
		{"cleared over nothing", emptied, cleared, `{"revision":6,"computer":{"workspaces":[]},"setup":{"computer":{},"connect":null},"connectors":{"secureMcp":{"tunnelId":null,"tunnelClient":null,"runtime":null,"confirmed":null}}}`},
		{"cleared over everything", everyMember, cleared, `{"revision":7,"computer":{"workspaces":[]},"setup":{"computer":{},"connect":null},"connectors":{"secureMcp":{"generation":8,"tunnelId":null,"tunnelClient":null,"credential":"stored","runtime":null,"confirmed":null}}}`},
		{"an empty connector", everyMember, connector.Delta{Connector: &connector.ConnectorDelta{}}, `{"revision":7,"computer":{"workspaces":[]},"setup":{"computer":{},"connect":null},"connectors":{"secureMcp":{"generation":8,"tunnelId":"tunnel","tunnelClient":{"executablePath":"/c","executableSha256":"sha","version":"v","protocol":"p","verifiedAt":"t"},"credential":"stored","chatgptApp":{"name":"app","tunnelId":"tunnel","connectorGeneration":8},"runtime":{"state":"ready","runtimeGeneration":"r","computerGeneration":4,"buildId":"b","connectorGeneration":8,"observedAt":"o"},"confirmed":{"tunnelId":"tunnel","connectorGeneration":8,"confirmedAt":"c"}}}}`},
		{"nothing", everyMember, connector.Delta{}, everyMember},
	} {
		before := object(t, row.before)
		next, err := recorded(before, row.delta)
		if err != nil {
			t.Fatal(row.name, err)
		}
		if got := string(document.Compact(next)); got != row.want {
			t.Errorf("%s\n got %s\nwant %s", row.name, got, row.want)
		}
		if row.delta.Unchanged() != (next == before) {
			t.Error(row.name, "is another document")
		}
	}
}

func TestASavedConnectorRecordIsRead(t *testing.T) {
	revision, tunnel, action, unavailable, workspace := uint64(12), "tunnel", "act", "gone", "w"
	full := `{"revision":12,"computer":{"computerId":"c","generation":4,"name":"n","workspaces":[` +
		`{"workspaceId":"w","root":"/w","rootIdentity":{"device":"1","inode":"2"},"accessCheck":{"checkId":"k","buildId":"b","computerGeneration":4,"verifiedAt":"t","rootIdentity":{"device":"3","inode":"4"},"writableByOthers":true}},` +
		`{"workspaceId":"bare"}]},` +
		`"setup":{"computer":{"verified":{"profile":"p","configRevision":4,"workspaceId":"w","runtimeGeneration":"r","buildId":"b","protocol":"m","verifiedAt":"v"}},` +
		`"connect":{"visited":true,"skipped":true,"configured":true,"reachable":"reachable","needsAction":"act","unavailable":"gone","outcomeUnknown":true,"recovery":"recover","more":1}},` +
		`"connectors":{"secureMcp":{"GENERATION":8,"profile":"farol","tunnelId":"tunnel",` +
		`"tunnelClient":{"executablePath":"/c","executableSha256":"sha","version":"v","protocol":"p","verifiedAt":"t","more":1},` +
		`"credential":"stored","chatgptApp":{"name":"app","tunnelId":"tunnel","connectorGeneration":8},` +
		`"runtime":{"state":"ready","runtimeGeneration":"r","computerGeneration":4,"buildId":"b","connectorGeneration":8,"observedAt":"o"},` +
		`"confirmed":{"tunnelId":"tunnel","connectorGeneration":8,"confirmedAt":"c"},"more":1}}}`
	for _, row := range []struct {
		name string
		text string
		want connector.Settings
	}{
		{
			"full",
			full,
			connector.Settings{
				Revision: revision,
				Computer: connector.Computer{
					Generation: 4,
					Workspaces: []connector.Workspace{
						{
							WorkspaceID: "w",
							RootIdentity: &connector.RootIdentity{
								Device: "1",
								Inode:  "2",
							},
							AccessCheck: &connector.AccessCheck{
								BuildID:            "b",
								ComputerGeneration: 4,
								VerifiedAt:         "t",
								RootIdentity: connector.RootIdentity{
									Device: "3",
									Inode:  "4",
								},
							},
						},
						{WorkspaceID: "bare"},
					},
					Verification: &snapshot.Verification{
						Profile:           "p",
						ConfigRevision:    4,
						WorkspaceID:       &workspace,
						RuntimeGeneration: "r",
						BuildID:           "b",
						Protocol:          "m",
						VerifiedAt:        "v",
					},
				},
				Connector: connector.Connector{
					Generation: 8,
					Profile:    "farol",
					TunnelID:   &tunnel,
					TunnelClient: &connector.TunnelClient{
						ClientSelection: connector.ClientSelection{
							ExecutablePath:   "/c",
							ExecutableSHA256: "sha",
							Version:          "v",
							Protocol:         "p",
						},
						VerifiedAt: "t",
					},
					Credential: connector.CredentialStored,
					ChatGPTApp: &connector.AppSelection{
						Name:                "app",
						TunnelID:            "tunnel",
						ConnectorGeneration: 8,
					},
					Runtime: &connector.Runtime{
						RuntimeObservation: connector.RuntimeObservation{
							State:              connector.RuntimeReady,
							RuntimeGeneration:  "r",
							ComputerGeneration: 4,
							BuildID:            "b",
						},
						ConnectorGeneration: 8,
						ObservedAt:          "o",
					},
					Confirmation: &connector.Confirmation{
						TunnelID:            "tunnel",
						ConnectorGeneration: 8,
						ConfirmedAt:         "c",
					},
				},
				Connect: connector.Readiness{
					Visited:        true,
					Skipped:        true,
					Configured:     true,
					Reachable:      snapshot.Reachable,
					NeedsAction:    &action,
					Unavailable:    &unavailable,
					OutcomeUnknown: true,
					Recovery:       "recover",
				},
			},
		},
		{"minimal", `{}`, connector.Settings{}},
		{
			"no folders",
			`{"computer":{"workspaces":[]}}`,
			connector.Settings{Computer: connector.Computer{Workspaces: []connector.Workspace{}}},
		},
	} {
		got, err := Held(object(t, row.text))
		if err != nil || !reflect.DeepEqual(got, row.want) {
			t.Errorf("%s: %+v %v", row.name, got, err)
		}
	}
	for _, text := range []string{
		`{"connectors":{"secureMcp":{"generation":"8"}}}`,
		`{"connectors":{"secureMcp":{"runtime":[]}}}`,
		`{"connectors":{"secureMcp":{"tunnelClient":{"version":1}}}}`,
		`{"computer":{"workspaces":{}}}`,
		`{"setup":{"connect":{"visited":1}}}`,
	} {
		if _, err := Held(object(t, text)); err == nil {
			t.Error("read", text)
		}
	}
}
