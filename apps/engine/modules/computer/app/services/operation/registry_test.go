package operation

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var (
	_ repo.ConnectorLedger = (*Records[*fileAttempt, *processAttempt, *fileAttempt])(nil)
	_ repo.SettingsLedger  = (*Records[*fileAttempt, *processAttempt, *fileAttempt])(nil)
)

// fileAttempt stands in for a mutation or scratch attempt.
type fileAttempt struct {
	workspace, path string
	generation      uint64
	unran, earlier  bool
}

func (a *fileAttempt) Unran() bool   { return a.unran }
func (a *fileAttempt) Earlier() bool { return a.earlier }

func (a *fileAttempt) Workspace() string  { return a.workspace }
func (a *fileAttempt) Path() string       { return a.path }
func (a *fileAttempt) Generation() uint64 { return a.generation }

type processAttempt struct {
	generation uint64
	facts      ledger.Process
	earlier    bool
}

func (a *processAttempt) Generation() uint64      { return a.generation }
func (a *processAttempt) Process() ledger.Process { return a.facts }
func (a *processAttempt) Earlier() bool           { return a.earlier }

type retainedObserver struct{}

func (*retainedObserver) Observe(context.Context, repo.SettingsObservation) (*mutation.Outcome, error) {
	return &mutation.Outcome{}, nil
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
	run := new(ledger.RunToken)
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
	if _, err := NewRecords[*fileAttempt, *processAttempt, *fileAttempt](LedgerDependencies{Claims: h.claims, Staging: h.staging.ports()}, claim); err != errDependencies {
		t.Fatal("missing gate accepted", err)
	}
	if _, err := NewRecords[*fileAttempt, *processAttempt, *fileAttempt](LedgerDependencies{Gate: h.gate, Claims: h.claims, Staging: h.staging.ports()}, nil); err != errDependencies {
		t.Fatal("missing claim accepted", err)
	}
	var none *testRecords
	if view, err := none.Mutations(); view != nil || err != errDependencies {
		t.Fatal("nil records has a mutation view", err)
	}
	if view, err := none.Processes(); view != nil || err != errDependencies {
		t.Fatal("nil records has a process view", err)
	}
	if view, err := none.Stages(); view != nil || err != errDependencies {
		t.Fatal("nil records has a stage view", err)
	}
	if (*Fields[*fileAttempt, *processAttempt, *fileAttempt])(nil).Entry() != (ledger.Entry{Missing: true}) {
		t.Fatal("absent record is not missing")
	}
}

// mutate admits one connector mutation as its service does and ends it.
func mutate(t *testing.T, view repo.Ledger[*fileAttempt], id string, attempt *fileAttempt, owner *ledger.RunToken, outcome ledger.Outcome) ledger.Refusal {
	t.Helper()
	refusal, err := view.Admit(context.Background(), repo.LedgerAdmission[*fileAttempt]{OperationID: id, Attempt: attempt, Owner: owner,
		Decide: func(h repo.LedgerHeld[*fileAttempt]) ledger.Refusal {
			_, exists := h.Attempt(id)
			return ledger.AdmitConnectorMutation(*h.State(), false, exists, h.Len())
		}})
	if err != nil {
		t.Fatal(id, err)
	}
	if refusal == ledger.Admitted {
		view.With(func(h repo.LedgerHeld[*fileAttempt]) { h.Finish(id, outcome) })
	}
	return refusal
}

var done = ledger.Outcome{Settled: true}

func TestASettledRecordLeavesAFullLedger(t *testing.T) {
	_, records, claimed := newRecords(t)
	view, err := records.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("refused before the engine")
	run := new(ledger.RunToken)
	// The oldest may not go: its outcome is unknown, or a self-test run owns it.
	mutate(t, view, "unknown", &fileAttempt{}, nil, ledger.Outcome{})
	mutate(t, view, "run", &fileAttempt{}, run, done)
	mutate(t, view, "refused", &fileAttempt{unran: true}, nil, ledger.Outcome{Failure: refused, Settled: true})
	mutate(t, view, "ran", &fileAttempt{}, nil, ledger.Outcome{Failure: refused, Settled: true})
	for n := 4; n < ledger.Capacity+2; n++ {
		if got := mutate(t, view, strconv.Itoa(n), &fileAttempt{}, nil, done); got != ledger.Admitted {
			t.Fatal("record", n, got)
		}
	}
	view.With(func(h repo.LedgerHeld[*fileAttempt]) {
		if h.Len() != ledger.Capacity {
			t.Error("resident", h.Len())
		}
		for _, id := range []string{"refused", "ran"} {
			attempt, ok := h.Attempt(id)
			if e := h.Entry(id); !ok || attempt != nil || !e.Rested || !e.Earlier || e.Phase != ledger.Settled {
				t.Error(id, attempt, e)
			}
		}
		// Only the refusal that the journal cannot tell is kept.
		if !errors.Is(h.Failure("refused"), refused) || h.Failure("ran") != nil {
			t.Error("kept failure", h.Failure("refused"), h.Failure("ran"))
		}
		for _, id := range []string{"unknown", "run"} {
			if attempt, _ := h.Attempt(id); attempt == nil || h.Entry(id).Rested {
				t.Error("rested", id)
			}
		}
	})
	claims := len(*claimed)
	for _, id := range []string{"refused", "ran"} {
		if got := mutate(t, view, id, &fileAttempt{}, nil, done); got != ledger.Exists || len(*claimed) != claims {
			t.Fatal("a rested ID ran again", id, got)
		}
	}
	// A rested record is no Settings edit, and owes retirement nothing.
	read, err := records.ReadEdit(context.Background(), "ran", settingsEdit)
	if err != nil || !read.Found || read.Read != ledger.SettingsCrossed {
		t.Fatal("rested record read as", read, err)
	}
	view.With(func(h repo.LedgerHeld[*fileAttempt]) { h.Finish("unknown", done) })
	if out, err := records.Freeze(context.Background(), FreezeCommand{Unknown: errors.New("unknown")}); err != nil || out.Retired != nil {
		t.Fatal("retirement", out, err)
	}
}

// A command that may have written beside its reach still withholds the self-test
// once it left memory.
func TestARestedCommandStillWithholdsTheSelfTest(t *testing.T) {
	_, records, _ := newRecords(t)
	view, err := records.Processes()
	if err != nil {
		t.Fatal(err)
	}
	collected := make(chan struct{})
	close(collected)
	command := func(id string, facts ledger.Process) {
		refusal, err := view.Admit(context.Background(), repo.LedgerAdmission[*processAttempt]{OperationID: id, Attempt: &processAttempt{facts: facts},
			Decide: func(h repo.LedgerHeld[*processAttempt]) ledger.Refusal {
				return ledger.AdmitConnectorProcess(*h.State(), false, h.Entries(), false, h.Len(), "participant", false)
			}})
		if refusal != ledger.Admitted || err != nil {
			t.Fatal(id, refusal, err)
		}
		view.With(func(h repo.LedgerHeld[*processAttempt]) { h.Finish(id, done) })
	}
	clean := ledger.Process{Result: true, Service: true, Published: true, Released: true, GroupConfirmed: true, DescendantConfirmed: true, Write: true, Collection: collected}
	loose := clean
	loose.DescendantConfirmed = false
	command("loose", loose)
	for n := 1; n < ledger.Capacity+1; n++ {
		command(strconv.Itoa(n), clean)
	}
	view.With(func(h repo.LedgerHeld[*processAttempt]) {
		if !h.Entry("loose").Rested {
			t.Fatal("the oldest command stayed")
		}
		withheld := 0
		h.Records()(func(id string, e ledger.Entry, _ *ledger.RunToken) bool {
			if !ledger.StagingEligible(e) {
				withheld++
				if id != "loose" {
					t.Error("withheld by", id)
				}
			}
			return true
		})
		if withheld != 1 {
			t.Error("withheld", withheld)
		}
	})
}

// Nothing leaves that the journal cannot answer for: the ledger stays full.
func TestALedgerOfUnknownOutcomesStaysFull(t *testing.T) {
	_, records, _ := newRecords(t)
	view, err := records.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	for n := range ledger.Capacity {
		mutate(t, view, strconv.Itoa(n), &fileAttempt{}, nil, ledger.Outcome{})
	}
	if got := mutate(t, view, "next", &fileAttempt{}, nil, done); got != ledger.Exhausted {
		t.Fatal(got)
	}
}

// What stays of a rested record holds no target and no attempt, so that a long
// lifetime keeps the mark and the one failure alone.
func TestARestedRecordKeepsNoTarget(t *testing.T) {
	record := &row[*fileAttempt, *processAttempt, *fileAttempt]{Workspace: "work", Path: "a/long/path", Generation: 3,
		Settled: true, ConnectorScope: true, Mutation: &fileAttempt{}}
	kept, ok := record.Rest()
	if !ok || !kept.Rested || kept.Workspace != "" || kept.Path != "" || kept.Generation != 0 || kept.Mutation != nil {
		t.Fatal(kept, ok)
	}
}

// Each kind of attempt says what of it the journal answers for, and only a
// mutation that never ran keeps its refusal once its record rests.
func TestARestedRecordKeepsOnlyTheRefusalOfAMutationThatNeverRan(t *testing.T) {
	refused := errors.New("refused")
	collected := make(chan struct{})
	close(collected)
	unstarted := ledger.Process{Collection: collected}
	type fields = Fields[*fileAttempt, *processAttempt, *fileAttempt]
	for name, test := range map[string]struct {
		record        fields
		earlier, kept bool
	}{
		"mutation that never ran":    {fields{Mutation: &fileAttempt{unran: true}}, false, true},
		"mutation that ran":          {fields{Mutation: &fileAttempt{}}, false, false},
		"mutation the journal held":  {fields{Mutation: &fileAttempt{unran: true, earlier: true}}, true, false},
		"command that never started": {fields{Process: &processAttempt{facts: unstarted}}, false, false},
		"command the journal held":   {fields{Process: &processAttempt{facts: unstarted, earlier: true}}, true, false},
		"record without its attempt": {fields{}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			record := test.record
			record.Settled, record.ConnectorScope, record.Failure = true, true, refused
			if got := record.Entry().Earlier; got != test.earlier {
				t.Fatal("earlier", got)
			}
			kept, ok := (*row[*fileAttempt, *processAttempt, *fileAttempt])(&record).Rest()
			if !ok || !kept.Rested || (kept.Failure == refused) != test.kept || kept.Failure != nil && !test.kept {
				t.Fatal(kept, ok)
			}
		})
	}
}
