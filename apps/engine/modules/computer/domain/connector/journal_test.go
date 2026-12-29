package connector

import (
	"encoding/json"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	"reflect"
	"testing"
)

func preparedJournal(t *testing.T, mode check.Mode) (Journal, Entry) {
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
func TestOriginalDispatchPhasesAreMonotonicAndUnknownCannotReplay(t *testing.T) {
	for _, mode := range []check.Mode{check.Bootstrap, check.Status} {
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
	j, e := preparedJournal(t, check.Status)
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
			s := testScope(check.Status)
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
	ours, e := preparedJournal(t, check.Status)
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

// The connection-check journal as stored: absent scope, receipt, challenge and
// document digest are omitted.
func TestCheckJournalGoldenBytes(t *testing.T) {
	request := Request{OperationID: "operation", Fingerprint: "fingerprint", ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
	scope := check.Scope{Mode: check.Bootstrap, ScopeDigest: "scope", BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "18446744073709551615", ComputerGeneration: "2", TunnelID: "tunnel", AppName: "a<b>&c\u2028ж", WorkspaceID: "work", ChallengeDigest: "challenge-digest", Challenge: "<&>", AttachmentDigest: "", CheckID: "", Model: "temporary-instant", PromptDigest: "prompt", DocumentDigest: "document"}
	older := scope
	older.Mode, older.Challenge, older.DocumentDigest, older.CheckID, older.AttachmentDigest = check.Status, "", "", "check", "attachment"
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
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		var read Journal
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}
