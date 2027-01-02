package settings

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

const (
	docFolder = "00000000-0000-4000-8000-000000000002"
	docRoot   = "/Users/fixture/alpha"
	docTime   = "2026-10-04T09:00:00.000Z"
)

// rich is a document in which a folder, a connector and a host have each proved
// everything, so that no invalidation has anything to do.
func rich(t *testing.T) *document.Object {
	t.Helper()
	text := strings.NewReplacer(
		"#A", strings.Repeat("a", 64), "#B", strings.Repeat("b", 64), "#C", strings.Repeat("c", 64),
		"#D", strings.Repeat("d", 64), "#E", strings.Repeat("e", 64), "#ROOT", docRoot, "#R", strings.Repeat("3", 64),
		"#W", docFolder, "#T", docTime,
	).Replace(`{
"schema":1,"revision":10,
"general":{"openAtLaunch":"home","sidebarDefault":"full","activityDetail":"summary"},
"computer":{"computerId":"00000000-0000-4000-8000-000000000001","generation":4,"name":"This Mac","commands":"workspace",
 "filePolicy":"approved-roots-v1","workspaces":[{"workspaceId":"#W","root":"#ROOT","label":"Alpha","access":"write",
 "excludedPaths":[],"rootIdentity":{"device":"1","inode":"11"},
 "gitMetadata":{"gitDirectory":"#ROOT/.git","commonDirectory":"#ROOT/.git"},"gitHistoryApproved":true,
 "accessCheck":{"buildId":"#C","computerGeneration":4,"verifiedAt":"#T","rootIdentity":{"device":"1","inode":"11"}}}],
 "pendingEdit":null},
"nativeHosts":{"generation":2,"codex":{"executablePath":"/opt/codex","executableSha256":"#A","version":"0.153.4",
 "protocol":"codex-app-server/v2","schemaSha256":"#B","verifiedAt":"#T",
 "localVerification":{"executableSha256":"#A","schemaSha256":"#B","buildId":"#C","verifiedAt":"#T"},
 "taskSource":{"hostGeneration":2,"localVerification":{"executableSha256":"#A","schemaSha256":"#B","buildId":"#C","verifiedAt":"#T"},
  "evidence":{"handoff":{"executablePath":"/opt/codex","executableSha256":"#A","baseSchemaSha256":"#B","status":"supported",
    "contract":{"version":"0.153.4","protocol":"codex-app-server/v2","schemaSha256":"#D","projectBoundCreateStatus":true}},
   "followup":{"executablePath":"/opt/codex","executableSha256":"#A","baseSchemaSha256":"#B","status":"supported",
    "contract":{"kind":"codex-followup-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"#D","schemaSha256":"#E"}}}},
 "liveVerification":{"model":"gpt-6-astra","executableSha256":"#A","schemaSha256":"#B","buildId":"#C","dynamicTool":"farol_ping","verifiedAt":"#T"},
 "agentVerification":{"model":"gpt-6-astra","executableSha256":"#A","schemaSha256":"#B","buildId":"#C","workspaceId":"#W",
  "computerGeneration":4,"transport":"codex-native-agent/spawn-prompt-sha256-v1","authorityRole":"agent","hostRole":null,
  "delegationDigest":"#D","parentThreadSha256":"#D","childThreadSha256":"#E","boundedRunning":true,"modelTurnsSubmitted":1,
  "fallbackAllowed":false,"descendantCount":0,"resultRefProtocol":"codex-app-server","resultRetention":"durable",
  "parentDelivery":"acknowledged","workspaceEnforcement":"not_verified","verifiedAt":"#T"}},
 "taskRoute":{"transport":"codex-shared-proxy/v1","socketPath":"/opt/codex.sock","expectedCodexHome":"/opt/home",
  "workspaceId":"#W","projectId":"00000000-0000-4000-8000-000000000009","projectRoot":"#ROOT",
  "projectIdentity":{"device":"1","inode":"11"},"gitCommonDirectory":"#ROOT/.git",
  "execution":{"sandbox":"read-only","approvalPolicy":"on-request"},"harness":"codex","computerGeneration":4,
  "hostGeneration":2,"approvedAt":"#T","expiresAt":1791104400000}},
"connectors":{"secureMcp":{"generation":3,"profile":"farol","tunnelId":"tunnel_fixture","tunnelClient":{
  "executablePath":"/opt/tunnel","executableSha256":"#D","version":"1.4.0","protocol":"openai-tunnel-client/v1","verifiedAt":"#T"},
 "credential":"stored","chatgptApp":{"name":"Farol","tunnelId":"tunnel_fixture","connectorGeneration":3},
 "runtime":{"state":"ready","connectorGeneration":3,"runtimeGeneration":"#R","computerGeneration":4,"buildId":"#C","observedAt":"#T"},
 "confirmed":{"tunnelId":"tunnel_fixture","connectorGeneration":3,"confirmedAt":"#T"}}},
"setup":{"journey":{"currentStep":"verify","dismissed":false},
 "chatgpt":{"visited":true,"skipped":false,"configured":false,"reachable":"unknown","verified":null,"needsAction":"Sign in.","unavailable":null,"outcomeUnknown":false},
 "computer":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","verified":{"profile":"readonly-computer/1","configRevision":4,"workspaceId":"#W","runtimeGeneration":"#R","buildId":"#C","protocol":"mcp/2025-06-18","verifiedAt":"#T"},"needsAction":null,"unavailable":null,"outcomeUnknown":false},
 "connect":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","needsAction":null,"unavailable":null,"outcomeUnknown":false},
 "hosts":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false},
 "verify":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false}}}`)
	d, err := document.Read([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// made is the answer of a change that must be admitted.
func made(t *testing.T, change Change, before *document.Object) *document.Object {
	t.Helper()
	next, err := change(before)
	if err != nil {
		t.Fatal(err)
	}
	checked, err := document.Parse(next)
	if err != nil {
		t.Fatalf("%v: %s", err, document.Compact(next))
	}
	return checked
}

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
	d := rich(t)
	if same, err := Patched(d, document.New()); err != nil || same != d {
		t.Fatal("an empty answer changed the document", err)
	}
	next, err := Patched(d, object(t, `{"revision":11,"name":"Desk",
		"added":{"workspaceId":"00000000-0000-4000-8000-000000000003","root":"/b","label":"B","access":"read","excludedPaths":[],"accessCheck":null},
		"folders":[{"workspaceId":"`+docFolder+`","access":"read","gitMetadata":null}],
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
	next, err = Patched(d, object(t, `{"removed":"`+docFolder+`"}`))
	if err != nil || len(next.List("computer.workspaces")) != 0 {
		t.Fatal(err)
	}
}

func TestPatchedRefusesAnAnswerForAnotherDocument(t *testing.T) {
	d := rich(t)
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
	d := rich(t)
	facts := Facts(d)
	_, pending := facts.At("computer").Member("pendingEdit")
	if pending || facts.Count("revision") != 10 || facts.Text("step.verified.workspaceId") != docFolder ||
		facts.Text("connector.tunnelId") != "tunnel_fixture" || facts.At("connect") == nil {
		t.Fatalf("%s", document.Compact(facts))
	}
}

func TestARecordedRuleChangesOnlyWhatItAnswers(t *testing.T) {
	before := rich(t)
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
	state, err := Read(rich(t))
	if err != nil {
		t.Fatal(err)
	}
	if state.Revision != 10 || state.Computer.Generation != 4 || len(state.Computer.Workspaces) != 1 {
		t.Fatalf("%+v", state)
	}
	w := state.Computer.Workspaces[0]
	if w.Root != docRoot || w.RootIdentity == nil || w.RootIdentity.Inode != "11" || w.AccessCheck == nil || w.GitMetadata == nil {
		t.Fatalf("%+v", w)
	}
}

func TestARuledChangeIsWrittenIntoTheDocument(t *testing.T) {
	before := rich(t)
	next, err := Ruled(func(s State) (Delta, error) { return Remove(s, docFolder) })(before)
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
	before := rich(t)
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
	d := rich(t)
	to := func(next *document.Object, err error) Change {
		return func(*document.Object) (*document.Object, error) { return next, err }
	}
	for name, row := range map[string]struct {
		change  Change
		takes   bool
		unknown bool
	}{
		"nothing":           {to(d, nil), false, false},
		"something":         {to(refolded(d, "access", "read"), nil), true, false},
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
