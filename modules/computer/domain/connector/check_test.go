package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func testDigest(value string) string {
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:])
}
func testRequest(n int) Request {
	return Request{OperationID: fmt.Sprintf("00000000-0000-4000-8000-%012d", n), Fingerprint: testDigest("caller"), ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
}
func testScope(mode Mode) Scope {
	s := Scope{Mode: mode, ScopeDigest: testDigest("scope"), BuildID: testDigest("build"), BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "1", ComputerGeneration: "1", TunnelID: "tunnel", AppName: "Farol Dev", WorkspaceID: "workspace", ChallengeDigest: testDigest("challenge"), Model: "temporary-instant", DocumentDigest: testDigest("document")}
	if mode == Status {
		s.CheckID = "49a0cb44-5c67-4aae-9b56-41db024507d3"
		s.AttachmentDigest = testDigest("proof")
	} else {
		s.Challenge = "challenge"
	}
	s.PromptDigest = testDigest(Prompt(s))
	return s
}
func preparedJournal(t *testing.T, mode Mode) (Journal, Entry) {
	t.Helper()
	j, first, err := (Journal{Entries: []Entry{}}).Begin(testRequest(1))
	if err != nil || !first {
		t.Fatal(err)
	}
	e, _ := j.Find(testRequest(1).OperationID)
	s := testScope(mode)
	e.Scope = &s
	e.Phase = Prepared
	j, err = j.Advance(e.Request.OperationID, e)
	if err != nil {
		t.Fatal(err)
	}
	return j, e
}
func TestOriginalIdentityAndChangedInputNeverBecomeFresh(t *testing.T) {
	j, e := preparedJournal(t, Status)
	again, first, err := j.Begin(e.Request)
	if err != nil || first || len(again.Entries) != 1 {
		t.Fatal("duplicate was not original observation", err)
	}
	changed := e.Request
	changed.Fingerprint = testDigest("changed caller")
	if _, _, err := j.Begin(changed); !errors.Is(err, ErrRefused) {
		t.Fatal("changed input accepted", err)
	}
	// A new owner click supersedes the unsettled earlier attempt: it is kept
	// as unknown (it was prepared), never re-sent and never verified.
	next, first, err := j.Begin(testRequest(2))
	if err != nil || !first {
		t.Fatal("repeated owner check was blocked", err)
	}
	if prior, _ := next.Find(e.Request.OperationID); prior.Phase != OutcomeUnknown || prior.Scope == nil {
		t.Fatal("superseded attempt was not retained as unknown", prior.Phase)
	}
	if _, err := next.Advance(e.Request.OperationID, e); err == nil {
		t.Fatal("superseded attempt advanced again")
	}
	copy, _ := j.Find(e.Request.OperationID)
	copy.Scope.AppName = "different"
	if original, _ := j.Find(e.Request.OperationID); original.Scope.AppName != "Farol Dev" {
		t.Fatal("observation mutated stored scope")
	}
}
func TestOriginalDispatchPhasesAreMonotonicAndUnknownCannotReplay(t *testing.T) {
	for _, mode := range []Mode{Bootstrap, Status} {
		t.Run(string(mode), func(t *testing.T) {
			j, e := preparedJournal(t, mode)
			e.Phase = DispatchIntent
			var err error
			j, err = j.Advance(e.Request.OperationID, e)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = j.Advance(e.Request.OperationID, e); err == nil {
				t.Fatal("duplicate intent admitted")
			}
			e.Phase = RefusedBeforeSend
			if _, err = j.Advance(e.Request.OperationID, e); err == nil {
				t.Fatal("post-intent no-Send invented")
			}
			e.Phase = OutcomeUnknown
			j, err = j.Advance(e.Request.OperationID, e)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(j)
			var reopened Journal
			if json.Unmarshal(raw, &reopened) != nil || !reopened.Valid() {
				t.Fatal("portable history invalid")
			}
			for _, phase := range []Phase{Prepared, DispatchIntent, SendAcknowledged, RefusedBeforeSend, Verified} {
				next := e
				next.Phase = phase
				if phase == Verified {
					next.Receipt = &Receipt{Kind: string(mode), CheckID: e.Scope.CheckID, Digest: testDigest("late proof")}
				}
				if _, err := reopened.Advance(e.Request.OperationID, next); err == nil {
					t.Fatalf("UNKNOWN replayed as %s", phase)
				}
			}
			if _, first, err := reopened.Begin(testRequest(2)); err != nil || !first {
				t.Fatal("unknown outcome blocked a new owner check", err)
			}
		})
	}
}
func TestCorrelatedReceiptCanConfirmLostSendAckButCannotChangeScope(t *testing.T) {
	j, e := preparedJournal(t, Status)
	e.Phase = DispatchIntent
	j, _ = j.Advance(e.Request.OperationID, e)
	confirmed := e
	confirmed.Phase = Verified
	confirmed.Receipt = &Receipt{Kind: "status", CheckID: e.Scope.CheckID, Digest: testDigest("original native proof")}
	wrong := confirmed
	wrong.Receipt = &Receipt{Kind: "status", CheckID: testRequest(4).OperationID, Digest: testDigest("other")}
	if _, err := j.Advance(e.Request.OperationID, wrong); err == nil {
		t.Fatal("wrong checkId accepted")
	}
	wrong = confirmed
	scope := *e.Scope
	scope.DocumentDigest = testDigest("other page")
	wrong.Scope = &scope
	if _, err := j.Advance(e.Request.OperationID, wrong); err == nil {
		t.Fatal("document changed at confirmation")
	}
	done, err := j.Advance(e.Request.OperationID, confirmed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = done.Advance(e.Request.OperationID, confirmed); err == nil {
		t.Fatal("terminal re-entered")
	}
	if _, first, err := done.Begin(testRequest(2)); err != nil || !first {
		t.Fatal("settled history blocked independent check", err)
	}
}
func TestPromptIsModeExactAndNeverUsesPassiveStatusForFreshCheck(t *testing.T) {
	status := testScope(Status)
	p := Prompt(status)
	// A ChatGPT connector caches its tool schema; an older cached schema has
	// no checkId. The prompt therefore never asks the model for an argument.
	if strings.Contains(p, status.CheckID) || strings.Contains(p, "checkId") || !strings.Contains(p, "computer_connection_status ONCE with no arguments") || strings.Contains(p, "farol_connector_verify") {
		t.Fatal(p)
	}
	boot := testScope(Bootstrap)
	if p = Prompt(boot); !strings.Contains(p, "farol_connector_verify ONCE") || !strings.Contains(p, "\"challenge\"") || !strings.Contains(p, "\"workspace\"") {
		t.Fatal(p)
	}
	boot.WorkspaceID = ""
	if p = Prompt(boot); !strings.Contains(p, "farol_connector_verify_catalogue ONCE") || !strings.Contains(p, "No workspace is configured") {
		t.Fatal(p)
	}
	for _, change := range []func(*Scope){func(s *Scope) { s.Challenge = "wrong" }, func(s *Scope) { s.CheckID = testRequest(3).OperationID }, func(s *Scope) { s.DocumentDigest = "invalid" }} {
		x := testScope(Bootstrap)
		change(&x)
		if ValidScope(x) {
			t.Fatal("invalid bootstrap scope accepted", x)
		}
	}
}

// History is never forgotten: owner clicks are low-rate, so every attempt is
// retained and no attempt is refused or dropped because of history size.
func TestRepeatedChecksKeepEveryAttemptAndNeverRefuse(t *testing.T) {
	j := Journal{Entries: []Entry{}}
	const total = 200
	for n := 1; n <= total; n++ {
		var err error
		j, _, err = j.Begin(testRequest(n))
		if err != nil {
			t.Fatal("history size refused an owner check", n, err)
		}
		if n%2 == 0 {
			// Even attempts reach dispatch intent; the next click settles
			// them as unknown. Odd ones stay claimed and settle as refused.
			e, _ := j.Find(testRequest(n).OperationID)
			s := testScope(Status)
			e.Scope, e.Phase = &s, Prepared
			if j, err = j.Advance(e.Request.OperationID, e); err != nil {
				t.Fatal(err)
			}
			e.Phase = DispatchIntent
			if j, err = j.Advance(e.Request.OperationID, e); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(j.Entries) != total || !j.Valid() {
		t.Fatal("attempts were dropped", len(j.Entries))
	}
	if _, first, err := j.Begin(testRequest(1)); err != nil || first {
		t.Fatal("replayed first operation ID became fresh", err)
	}
	for n := 1; n < total; n++ {
		e, ok := j.Find(testRequest(n).OperationID)
		want := RefusedBeforeSend
		if n%2 == 0 {
			want = OutcomeUnknown
		}
		if !ok || e.Phase != want {
			t.Fatal("attempt forgotten or rewritten", n, e.Phase)
		}
	}
}
func TestImportKeepsPredecessorAttemptsAndRefusesADifferentAttempt(t *testing.T) {
	ours, e := preparedJournal(t, Status)
	e.Phase = DispatchIntent
	ours, err := ours.Advance(e.Request.OperationID, e)
	if err != nil {
		t.Fatal(err)
	}
	earlier := e
	earlier.Phase = Prepared
	merged, err := ours.Import(Journal{Entries: []Entry{earlier}})
	if err == nil {
		merged, err = merged.Import(Journal{Entries: []Entry{{Request: testRequest(2), Phase: Claimed}}})
	}
	if err != nil || len(merged.Entries) != 2 {
		t.Fatal("predecessor attempts not imported", err)
	}
	if got, _ := merged.Find(e.Request.OperationID); got.Phase != DispatchIntent {
		t.Fatal("our more advanced record was replaced", got.Phase)
	}
	if got, _ := merged.Find(testRequest(2).OperationID); got.Phase != RefusedBeforeSend {
		t.Fatal("ended predecessor claim was not settled", got.Phase)
	}
	for _, change := range []func(*Entry){
		func(x *Entry) { x.Request.Fingerprint = testDigest("other") },
		func(x *Entry) { s := *x.Scope; s.ScopeDigest = testDigest("other"); x.Scope = &s },
		func(x *Entry) { x.Phase = OutcomeUnknown },
	} {
		other := e
		change(&other)
		if _, err := ours.Import(Journal{Entries: []Entry{other}}); !errors.Is(err, ErrRefused) {
			t.Fatal("a different attempt under a known ID was merged", other.Phase)
		}
	}
}

// A check scope names an endpoint by four fields; the profile is not one.
func TestScopeSameEndpointComparesBuildBackendRuntimeAndConnectorGeneration(t *testing.T) {
	s := testScope(Status)
	b := Binding{BuildID: s.BuildID, ProfileID: "profile", BackendGeneration: s.BackendGeneration, RuntimeID: s.RuntimeID, ConnectorGeneration: s.ConnectorGeneration}
	if !s.SameEndpoint(b) {
		t.Fatal("exact endpoint refused")
	}
	other := b
	other.ProfileID = "other"
	if !s.SameEndpoint(other) {
		t.Fatal("the profile is not part of a check scope")
	}
	for name, change := range map[string]func(*Binding){
		"build":                func(b *Binding) { b.BuildID = "other" },
		"backend generation":   func(b *Binding) { b.BackendGeneration = "other" },
		"runtime":              func(b *Binding) { b.RuntimeID = "other" },
		"connector generation": func(b *Binding) { b.ConnectorGeneration = "other" },
	} {
		changed := b
		change(&changed)
		if s.SameEndpoint(changed) {
			t.Fatal(name, "accepted")
		}
	}
}

// The correlation digest covers exactly these JSON names, in this order.
func TestCheckCorrelationIsTheDigestOfTheExactCorrelationJSON(t *testing.T) {
	got, err := CheckCorrelation("parent", "scope", "check", "proof", "runtime")
	want := testDigest(`{"parentOperationId":"parent","scopeDigest":"scope","checkId":"check","goProofDigest":"proof","runtimeId":"runtime"}`)
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	if again, _ := CheckCorrelation("parent", "scope", "", "proof", "runtime"); again == got {
		t.Fatal("the check ID is not covered")
	}
}

// The acknowledgement table of one successful status observation.
func TestObserveStatusAcknowledgesOnlyTheArmedCheckOnItsOwnSocket(t *testing.T) {
	const armed, other = "armed", "other"
	id := func(v string) *string { return &v }
	for _, row := range []struct {
		name          string
		expected, ack string
		send, socket  bool
		query         *string
		acknowledge   bool
		echo          string
	}{
		{"socket nothing armed", "", "", true, true, nil, false, ""},
		{"socket nothing armed exact", "", "", true, true, id(""), false, ""},
		{"socket argument-free before send", armed, "", false, true, nil, false, ""},
		{"socket argument-free after send", armed, "", true, true, nil, true, armed},
		{"socket argument-free already acknowledged", armed, armed, true, true, nil, false, ""},
		{"socket argument-free over another", armed, other, true, true, nil, false, ""},
		{"socket exact before send", armed, "", false, true, id(armed), true, armed},
		{"socket exact again", armed, armed, true, true, id(armed), true, armed},
		{"socket exact over another", armed, other, false, true, id(armed), true, armed},
		{"socket other ID", armed, "", true, true, id(other), false, ""},
		{"host argument-free", armed, armed, true, false, nil, false, ""},
		{"host exact unacknowledged", armed, "", true, false, id(armed), false, ""},
		{"host exact acknowledged", armed, armed, true, false, id(armed), false, armed},
		{"host other acknowledgement", armed, other, true, false, id(other), false, ""},
	} {
		acknowledge, echo := ObserveStatus(row.expected, row.ack, row.send, row.socket, row.query)
		got := ""
		if echo != nil {
			got = *echo
		}
		if acknowledge != row.acknowledge || got != row.echo || (echo == nil) != (row.echo == "") {
			t.Fatal(row.name, acknowledge, got)
		}
	}
}

// The connection-check journal as stored: absent scope, receipt, challenge and
// document digest are omitted.
func TestCheckJournalGoldenBytes(t *testing.T) {
	request := Request{OperationID: "operation", Fingerprint: "fingerprint", ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
	scope := Scope{Mode: Bootstrap, ScopeDigest: "scope", BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "18446744073709551615", ComputerGeneration: "2", TunnelID: "tunnel", AppName: "a<b>&c\u2028ж", WorkspaceID: "work", ChallengeDigest: "challenge-digest", Challenge: "<&>", AttachmentDigest: "", CheckID: "", Model: "temporary-instant", PromptDigest: "prompt", DocumentDigest: "document"}
	older := scope
	older.Mode, older.Challenge, older.DocumentDigest, older.CheckID, older.AttachmentDigest = Status, "", "", "check", "attachment"
	for _, tc := range []struct {
		name  string
		value Journal
		want  string
	}{
		{"CheckNil", Journal{}, `{"entries":null}`},
		{"CheckEmpty", Journal{Entries: []Entry{}}, `{"entries":[]}`},
		{"CheckFull", Journal{Entries: []Entry{
			{Request: request, Phase: Claimed},
			{Request: request, Phase: Prepared, Scope: &scope},
			{Request: request, Phase: Verified, Scope: &older, Receipt: &Receipt{CheckID: "check", Kind: "status", Digest: "receipt"}},
		}}, `{"entries":[{"request":{"operationId":"operation","fingerprint":"fingerprint","profileId":"profile","ownerId":"owner","computerId":"computer"},"phase":"claimed"},{"request":{"operationId":"operation","fingerprint":"fingerprint","profileId":"profile","ownerId":"owner","computerId":"computer"},"phase":"prepared","scope":{"mode":"bootstrap","scopeDigest":"scope","buildId":"build","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"18446744073709551615","computerGeneration":"2","tunnelId":"tunnel","appName":"a\u003cb\u003e\u0026c\u2028ж","workspaceId":"work","challengeDigest":"challenge-digest","challenge":"\u003c\u0026\u003e","attachmentDigest":"","checkId":"","model":"temporary-instant","promptDigest":"prompt","documentDigest":"document"}},{"request":{"operationId":"operation","fingerprint":"fingerprint","profileId":"profile","ownerId":"owner","computerId":"computer"},"phase":"verified","scope":{"mode":"status","scopeDigest":"scope","buildId":"build","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"18446744073709551615","computerGeneration":"2","tunnelId":"tunnel","appName":"a\u003cb\u003e\u0026c\u2028ж","workspaceId":"work","challengeDigest":"challenge-digest","attachmentDigest":"attachment","checkId":"check","model":"temporary-instant","promptDigest":"prompt"},"receipt":{"checkId":"check","kind":"status","digest":"receipt"}}]}`},
	} {
		got, err := json.Marshal(tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("GOLDEN %s %s GOLDEND %v", tc.name, got, err)
		}
		var read Journal
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}
