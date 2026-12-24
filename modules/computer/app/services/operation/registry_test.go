package operation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/ledger"
)

var (
	_ repo.ConnectorLedger = (*Records[*fileAttempt, *processAttempt, *fileAttempt])(nil)
	_ repo.SettingsLedger  = (*Records[*fileAttempt, *processAttempt, *fileAttempt])(nil)
)

// fileAttempt stands in for a mutation or scratch attempt.
type fileAttempt struct {
	workspace, path string
	generation      uint64
	unran           bool
}

func (a *fileAttempt) Unran() bool { return a != nil && a.unran }

func (a *fileAttempt) Workspace() string  { return a.workspace }
func (a *fileAttempt) Path() string       { return a.path }
func (a *fileAttempt) Generation() uint64 { return a.generation }

type processAttempt struct {
	generation uint64
	facts      ledger.Process
}

func (a *processAttempt) Generation() uint64      { return a.generation }
func (a *processAttempt) Process() ledger.Process { return a.facts }

type retainedObserver struct{}

func (*retainedObserver) Observe(context.Context, repo.SettingsObservation) (*repo.SettingsAnswer, error) {
	return &repo.SettingsAnswer{}, nil
}

type testRecords = Records[*fileAttempt, *processAttempt, *fileAttempt]

// newRecords is one Records over the harness's gates and claim set; viewed
// lists the operation IDs its views claimed.
func newRecords(t *testing.T) (*harness, *testRecords, *[]string) {
	t.Helper()
	h := newHarness(t)
	viewed := &[]string{}
	out, err := NewRecords[*fileAttempt, *processAttempt, *fileAttempt](LedgerDependencies{Gate: h.gate, Claims: h.claims, Staging: h.staging.ports()},
		func(id string) error {
			if h.gate.held.Load() {
				t.Error("view claimed under the ledger gate")
			}
			*viewed = append(*viewed, id)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	return h, out, viewed
}

var settingsEdit = ledger.Edit{Workspace: "work", Path: "note.md", Generation: 3}

func admitting(state ledger.State) ledger.Refusal {
	if state.Frozen {
		return ledger.Frozen
	}
	return ledger.Admitted
}

func TestRecordsKeepEveryAttemptKindInOneLedger(t *testing.T) {
	_, records, viewed := newRecords(t)
	mutations, err := records.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	processes, err := records.Processes()
	if err != nil {
		t.Fatal(err)
	}
	stages, err := records.Stages()
	if err != nil {
		t.Fatal(err)
	}
	run := new(repo.RunToken)
	decide := func(h repo.LedgerHeld[*fileAttempt]) ledger.Refusal { return admitting(*h.State()) }
	mutation := &fileAttempt{workspace: "work", path: "a", generation: 3}
	if refusal, err := mutations.Admit(context.Background(), repo.LedgerAdmission[*fileAttempt]{OperationID: "mutation", Attempt: mutation, Owner: run, Decide: decide}); refusal != ledger.Admitted || err != nil {
		t.Fatal(refusal, err)
	}
	process := &processAttempt{generation: 4}
	if refusal, err := processes.Admit(context.Background(), repo.LedgerAdmission[*processAttempt]{OperationID: "process", Attempt: process,
		Decide: func(repo.LedgerHeld[*processAttempt]) ledger.Refusal { return ledger.Admitted }}); refusal != ledger.Admitted || err != nil {
		t.Fatal(refusal, err)
	}
	stage := &fileAttempt{workspace: "work", path: "scratch", generation: 5}
	if refusal, err := stages.Admit(context.Background(), repo.LedgerAdmission[*fileAttempt]{OperationID: "stage", Attempt: stage, Decide: decide}); refusal != ledger.Admitted || err != nil {
		t.Fatal(refusal, err)
	}
	// One map: every view sees every ID, and none replaces another's record.
	if refusal, err := processes.Admit(context.Background(), repo.LedgerAdmission[*processAttempt]{OperationID: "mutation", Attempt: process,
		Decide: func(repo.LedgerHeld[*processAttempt]) ledger.Refusal { return ledger.Admitted }}); refusal != ledger.Exists || err != nil {
		t.Fatal("a second view replaced a record", refusal, err)
	}
	if len(*viewed) != 3 {
		t.Fatal("views did not claim through the given claim", *viewed)
	}
	got := RecordsFixtureOf(records).Records()
	if m := got["mutation"]; m == nil || !m.Pending || !m.ConnectorScope || m.Mutation != mutation || m.Run != run || m.Workspace != "work" || m.Path != "a" || m.Generation != 3 || m.Entry().Edit != nil || m.Entry().Scratch {
		t.Fatalf("mutation record %#v", m)
	}
	if p := got["process"]; p == nil || !p.Pending || !p.ConnectorScope || p.Process != process || p.Generation != 4 || p.Entry().Process == nil {
		t.Fatalf("process record %#v", p)
	}
	if s := got["stage"]; s == nil || !s.Pending || s.ConnectorScope || s.Stage != stage || s.Path != "scratch" || !s.Entry().Scratch {
		t.Fatalf("stage record %#v", s)
	}
}

func TestRecordsSettingsEditKeepsItsObserverAndSettlesOnlyItsIdentity(t *testing.T) {
	h, records, viewed := newRecords(t)
	ctx := context.Background()
	if refusal, err := records.CheckEdit(ctx); refusal != ledger.Admitted || err != nil {
		t.Fatal(refusal, err)
	}
	refusal, admission, err := records.AdmitEdit(ctx, "edit", settingsEdit)
	if refusal != ledger.Admitted || err != nil || admission == nil {
		t.Fatal(refusal, admission, err)
	}
	// The edit claims in the ledger's own claim set, not through the views.
	if _, err := h.claims.Claim(ctx, ClaimCommand{OperationID: "edit"}); err == nil || len(*viewed) != 0 {
		t.Fatal("edit did not claim in the claim set", *viewed)
	}
	if record, err := records.ReadEdit(ctx, "edit", settingsEdit); err != nil || !record.Found || record.Read != ledger.SettingsPending {
		t.Fatal("pending edit", record, err)
	}
	observer, failure := &retainedObserver{}, errors.New("kept")
	admission.Finish(ctx, ledger.Outcome{Failure: failure}, observer)
	admission.Finish(ctx, ledger.Outcome{Settled: true}, nil)
	record, err := records.ReadEdit(ctx, "edit", settingsEdit)
	if err != nil || record.Read != ledger.SettingsReadable || record.Observer != observer || record.Failure != failure {
		t.Fatal("finished edit", record, err)
	}
	stored := RecordsFixtureOf(records).Records()["edit"]
	if stored.Settled || stored.Pending {
		t.Fatal("a failed execution settled, or a second finish changed it")
	}
	other := settingsEdit
	other.Path = "other"
	if record, err := records.ReadEdit(ctx, "edit", other); err != nil || record.Read != ledger.SettingsCrossed || record.Observer != nil || record.Failure != nil {
		t.Fatal("crossed identity disclosed the record", record, err)
	}
	if err := records.SettleEdit(ctx, "edit", other); err != nil || stored.Settled {
		t.Fatal("another identity settled the edit", err)
	}
	if err := records.SettleEdit(ctx, "edit", settingsEdit); err != nil || !stored.Settled {
		t.Fatal("exact identity did not settle", err)
	}
	if refusal, admission, err := records.AdmitEdit(ctx, "edit", settingsEdit); refusal == ledger.Admitted || admission != nil || err != nil {
		t.Fatal("consumed ID admitted again", refusal, err)
	}
}

func TestRecordsRefusedEditClaimStaysSettled(t *testing.T) {
	h, records, _ := newRecords(t)
	ctx := context.Background()
	if _, err := h.claims.Claim(ctx, ClaimCommand{OperationID: "edit"}); err != nil {
		t.Fatal(err)
	}
	refusal, admission, err := records.AdmitEdit(ctx, "edit", settingsEdit)
	if err == nil || admission != nil || refusal == ledger.Admitted {
		t.Fatal("refused claim admitted", refusal, admission, err)
	}
	stored := RecordsFixtureOf(records).Records()["edit"]
	if stored == nil || !stored.Settled || stored.Failure != err {
		t.Fatalf("refused claim record %#v", stored)
	}
}

func TestRecordsRecoveryAndFreeze(t *testing.T) {
	_, records, _ := newRecords(t)
	ctx := context.Background()
	if d, err := records.RecoveryDisposition(ctx, false); err != nil || d != ledger.SettledLedger {
		t.Fatal(d, err)
	}
	if reserved, err := records.ReserveRecovery(ctx); err != nil || !reserved {
		t.Fatal(reserved, err)
	}
	if refusal, err := records.CheckEdit(ctx); err != nil || refusal == ledger.Admitted {
		t.Fatal("reserved ledger admitted an edit", refusal, err)
	}
	records.ReleaseRecovery()
	unknown := errors.New("unknown")
	if out, err := records.Freeze(ctx, FreezeCommand{Unconfirmed: true, Unknown: unknown}); err != nil || out.Retired != unknown {
		t.Fatal(out, err)
	}
	if refusal, admission, err := records.AdmitEdit(ctx, "late", settingsEdit); refusal == ledger.Admitted || admission != nil || err != nil {
		t.Fatal("frozen ledger admitted", refusal, err)
	}
}

func TestRecordsNeedEveryPort(t *testing.T) {
	h := newHarness(t)
	claim := func(string) error { return nil }
	if _, err := NewRecords[*fileAttempt, *processAttempt, *fileAttempt](LedgerDependencies{Claims: h.claims, Staging: h.staging.ports()}, claim); err != ErrDependencies {
		t.Fatal("missing gate accepted", err)
	}
	if _, err := NewRecords[*fileAttempt, *processAttempt, *fileAttempt](LedgerDependencies{Gate: h.gate, Claims: h.claims, Staging: h.staging.ports()}, nil); err != ErrDependencies {
		t.Fatal("missing claim accepted", err)
	}
	var none *testRecords
	if view, err := none.Mutations(); view != nil || err != ErrDependencies {
		t.Fatal("nil records has a mutation view", err)
	}
	if view, err := none.Processes(); view != nil || err != ErrDependencies {
		t.Fatal("nil records has a process view", err)
	}
	if view, err := none.Stages(); view != nil || err != ErrDependencies {
		t.Fatal("nil records has a stage view", err)
	}
	if (*Fields[*fileAttempt, *processAttempt, *fileAttempt])(nil).Entry() != (ledger.Entry{Missing: true}) {
		t.Fatal("absent record is not missing")
	}
}
