package ledger

import (
	"context"
	"errors"
	"strconv"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var (
	_ repoport.ConnectorLedger = (*Capability[*fileAttempt, *processAttempt])(nil)
	_ repoport.SettingsLedger  = (*Capability[*fileAttempt, *processAttempt])(nil)
)

// fileAttempt stands in for a mutation attempt.
type fileAttempt struct {
	workspace  string
	path       string
	generation uint64
	unran      bool
	earlier    bool
}

func (a *fileAttempt) Unran() bool   { return a.unran }
func (a *fileAttempt) Earlier() bool { return a.earlier }

func (a *fileAttempt) Workspace() string       { return a.workspace }
func (a *fileAttempt) Path() string            { return a.path }
func (a *fileAttempt) Client() identity.Client { return identity.ChatGPT }
func (a *fileAttempt) Generation() uint64      { return a.generation }

type processAttempt struct {
	generation uint64
	facts      ledger.Process
	earlier    bool
}

func (a *processAttempt) Client() identity.Client { return identity.ChatGPT }
func (a *processAttempt) Generation() uint64      { return a.generation }
func (a *processAttempt) Process() ledger.Process { return a.facts }
func (a *processAttempt) Earlier() bool           { return a.earlier }

type retainedObserver struct{}

func (*retainedObserver) ObserveEdit(context.Context, repoport.SettingsObservation) (*mutation.Outcome, error) {
	return &mutation.Outcome{}, nil
}

type testRecords = Capability[*fileAttempt, *processAttempt]

// recordOf is a copy of the record of id, nil for none.
func recordOf(r *testRecords, id string) (out *row[*fileAttempt, *processAttempt]) {
	under(r.ledger, func() {
		if found := r.ledger.records[id]; found != nil {
			kept := *found
			out = &kept
		}
	})
	return out
}

// newRecords is one Records over the harness's gates and claim set; viewed
// lists the operation IDs its views claimed.
func newRecords(t *testing.T) (*harness, *testRecords, *[]string) {
	t.Helper()
	h := newHarness(t)
	viewed := &[]string{}
	out, err := New[*fileAttempt, *processAttempt](Deps{
		Gate:   h.gate,
		Claims: h.claims,
		Ready:  h.probe.port(),
	},
		consumeStub(func(id string) error {
			if h.gate.held.Load() {
				t.Error("view claimed under the ledger gate")
			}
			*viewed = append(*viewed, id)
			return nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	return h, out, viewed
}

var settingsEdit = ledger.Edit{
	Workspace:  "work",
	Path:       "note.md",
	Generation: 3,
}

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
	decide := func(h repoport.LedgerHeld[*fileAttempt]) ledger.Refusal { return admitting(*h.State()) }
	attempt := &fileAttempt{
		workspace:  "work",
		path:       "a",
		generation: 3,
	}
	if refusal, err := mutations.AdmitOperation(context.Background(), repoport.LedgerAdmission[*fileAttempt]{
		OperationID: "mutation",
		Attempt:     attempt,
		Decide:      decide,
	}); refusal != ledger.Admitted || err != nil {
		t.Fatal(refusal, err)
	}
	process := &processAttempt{generation: 4}
	if refusal, err := processes.AdmitOperation(context.Background(), repoport.LedgerAdmission[*processAttempt]{
		OperationID: "process",
		Attempt:     process,
		Decide:      func(repoport.LedgerHeld[*processAttempt]) ledger.Refusal { return ledger.Admitted },
	}); refusal != ledger.Admitted || err != nil {
		t.Fatal(refusal, err)
	}
	// One map: every view sees every ID, and none replaces another's record.
	if refusal, err := processes.AdmitOperation(context.Background(), repoport.LedgerAdmission[*processAttempt]{
		OperationID: "mutation",
		Attempt:     process,
		Decide:      func(repoport.LedgerHeld[*processAttempt]) ledger.Refusal { return ledger.Admitted },
	}); refusal != ledger.Exists || err != nil {
		t.Fatal("a second view replaced a record", refusal, err)
	}
	if len(*viewed) != 2 {
		t.Fatal("views did not claim through the given claim", *viewed)
	}
	if m := recordOf(records, "mutation"); m == nil || m.Entry().Client != identity.ChatGPT || !m.Pending || !m.ConnectorScope || m.Mutation != attempt || m.Workspace != "work" || m.Path != "a" || m.Generation != 3 || m.Entry().Edit != nil {
		t.Fatalf("mutation record %#v", m)
	}
	if p := recordOf(records, "process"); p == nil || p.Entry().Client != identity.ChatGPT || !p.Pending || !p.ConnectorScope || p.Process != process || p.Generation != 4 || p.Entry().Process == nil {
		t.Fatalf("process record %#v", p)
	}
}

func TestRecordsSettingsEditKeepsItsObserverAndSettlesOnlyItsIdentity(t *testing.T) {
	h, records, viewed := newRecords(t)
	ctx := context.Background()
	if refusal, err := records.CheckEdit(ctx); refusal != ledger.Admitted || err != nil {
		t.Fatal(refusal, err)
	}
	admitted, err := records.AdmitEdit(ctx, repoport.EditParams{
		Operation: "edit",
		Edit:      settingsEdit,
	})
	if admitted.Refusal != ledger.Admitted || err != nil || admitted.Admission == nil {
		t.Fatal(admitted.Refusal, admitted.Admission, err)
	}
	// The edit claims in the ledger's own claim set, not through the views.
	if err := h.claims.Claim(ctx, "edit"); err == nil || len(*viewed) != 0 {
		t.Fatal("edit did not claim in the claim set", *viewed)
	}
	if record, err := records.ReadEdit(ctx, repoport.EditParams{
		Operation: "edit",
		Edit:      settingsEdit,
	}); err != nil || !record.Found || record.Read != ledger.SettingsPending {
		t.Fatal("pending edit", record, err)
	}
	observer, failure := &retainedObserver{}, errors.New("kept")
	admitted.Admission.Finish(ctx, repoport.SettingsFinishParams{
		Outcome:  ledger.Outcome{Failure: failure},
		Observer: observer,
	})
	admitted.Admission.Finish(ctx, repoport.SettingsFinishParams{
		Outcome:  ledger.Outcome{Settled: true},
		Observer: nil,
	})
	record, err := records.ReadEdit(ctx, repoport.EditParams{
		Operation: "edit",
		Edit:      settingsEdit,
	})
	if err != nil || record.Read != ledger.SettingsReadable || record.Observer != observer || record.Failure != failure {
		t.Fatal("finished edit", record, err)
	}
	if stored := recordOf(records, "edit"); stored.Settled || stored.Pending {
		t.Fatal("a failed execution settled, or a second finish changed it")
	}
	other := settingsEdit
	other.Path = "other"
	if record, err := records.ReadEdit(ctx, repoport.EditParams{
		Operation: "edit",
		Edit:      other,
	}); err != nil || record.Read != ledger.SettingsCrossed || record.Observer != nil || record.Failure != nil {
		t.Fatal("crossed identity disclosed the record", record, err)
	}
	if err := records.SettleEdit(ctx, repoport.EditParams{
		Operation: "edit",
		Edit:      other,
	}); err != nil || recordOf(records, "edit").Settled {
		t.Fatal("another identity settled the edit", err)
	}
	if err := records.SettleEdit(ctx, repoport.EditParams{
		Operation: "edit",
		Edit:      settingsEdit,
	}); err != nil || !recordOf(records, "edit").Settled {
		t.Fatal("exact identity did not settle", err)
	}
	if admitted, err := records.AdmitEdit(ctx, repoport.EditParams{
		Operation: "edit",
		Edit:      settingsEdit,
	}); admitted.Refusal == ledger.Admitted || admitted.Admission != nil || err != nil {
		t.Fatal("consumed ID admitted again", admitted.Refusal, err)
	}
}

func TestRecordsRefusedEditClaimStaysSettled(t *testing.T) {
	h, records, _ := newRecords(t)
	ctx := context.Background()
	if err := h.claims.Claim(ctx, "edit"); err != nil {
		t.Fatal(err)
	}
	admitted, err := records.AdmitEdit(ctx, repoport.EditParams{
		Operation: "edit",
		Edit:      settingsEdit,
	})
	if err == nil || admitted.Admission != nil || admitted.Refusal == ledger.Admitted {
		t.Fatal("refused claim admitted", admitted.Refusal, admitted.Admission, err)
	}
	stored := recordOf(records, "edit")
	if stored == nil || !stored.Settled || stored.Failure != err {
		t.Fatalf("refused claim record %#v", stored)
	}
}

func TestRecordsRecoveryAndFreeze(t *testing.T) {
	_, records, _ := newRecords(t)
	ctx := context.Background()
	if d, err := records.RecoveryDisposition(ctx, repoport.RecoveryDispositionParams{
		Client:   identity.ChatGPT,
		Reserved: false,
	}); err != nil || d != ledger.SettledLedger {
		t.Fatal(d, err)
	}
	if reserved, err := records.ReserveRecovery(ctx, identity.ChatGPT); err != nil || !reserved {
		t.Fatal(reserved, err)
	}
	if refusal, err := records.CheckEdit(ctx); err != nil || refusal == ledger.Admitted {
		t.Fatal("reserved ledger admitted an edit", refusal, err)
	}
	records.ReleaseRecovery(identity.ChatGPT)
	view, err := records.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	mutate(t, view, "open", &fileAttempt{}, ledger.Outcome{})
	unknown := errors.New("unknown")
	if out, err := records.Freeze(ctx, FreezeCommand{Unknown: unknown}); err != nil || out.Retired != unknown {
		t.Fatal(out, err)
	}
	if admitted, err := records.AdmitEdit(ctx, repoport.EditParams{
		Operation: "late",
		Edit:      settingsEdit,
	}); admitted.Refusal == ledger.Admitted || admitted.Admission != nil || err != nil {
		t.Fatal("frozen ledger admitted", admitted.Refusal, err)
	}
}

// mutate admits one connector mutation as its service does and ends it.
func mutate(t *testing.T, view repoport.Ledger[*fileAttempt], id string, attempt *fileAttempt, outcome ledger.Outcome) ledger.Refusal {
	t.Helper()
	refusal, err := view.AdmitOperation(context.Background(), repoport.LedgerAdmission[*fileAttempt]{
		OperationID: id,
		Attempt:     attempt,
		Decide: func(h repoport.LedgerHeld[*fileAttempt]) ledger.Refusal {
			existing := h.Attempt(id)
			return ledger.AdmitConnectorMutation(*h.State(), attempt.Client(), existing != nil, h.Len())
		},
	})
	if err != nil {
		t.Fatal(id, err)
	}
	if refusal == ledger.Admitted {
		view.WithGate(func(h repoport.LedgerHeld[*fileAttempt]) {
			h.Finish(repoport.LedgerFinishParams{
				ID:      id,
				Outcome: outcome,
			})
		})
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
	// The oldest may not go: its outcome is unknown.
	mutate(t, view, "unknown", &fileAttempt{}, ledger.Outcome{})
	mutate(t, view, "refused", &fileAttempt{unran: true}, ledger.Outcome{
		Failure: refused,
		Settled: true,
	})
	mutate(t, view, "ran", &fileAttempt{}, ledger.Outcome{
		Failure: refused,
		Settled: true,
	})
	for n := 3; n < ledger.Capacity+2; n++ {
		if got := mutate(t, view, strconv.Itoa(n), &fileAttempt{}, done); got != ledger.Admitted {
			t.Fatal("record", n, got)
		}
	}
	view.WithGate(func(h repoport.LedgerHeld[*fileAttempt]) {
		if h.Len() != ledger.Capacity {
			t.Error("resident", h.Len())
		}
		for _, id := range []string{"refused", "ran"} {
			record := h.Attempt(id)
			if e := h.Entry(id); record == nil || record.Value != nil || !e.Rested || !e.Earlier || e.Phase != ledger.Settled {
				t.Error(id, record, e)
			}
		}
		// Only the refusal that the journal cannot tell is kept.
		if !errors.Is(h.Failure("refused"), refused) || h.Failure("ran") != nil {
			t.Error("kept failure", h.Failure("refused"), h.Failure("ran"))
		}
		if record := h.Attempt("unknown"); record == nil || record.Value == nil || h.Entry("unknown").Rested {
			t.Error("rested unknown")
		}
	})
	claims := len(*claimed)
	for _, id := range []string{"refused", "ran"} {
		if got := mutate(t, view, id, &fileAttempt{}, done); got != ledger.Exists || len(*claimed) != claims {
			t.Fatal("a rested ID ran again", id, got)
		}
	}
	// A rested record is no Settings edit, and owes retirement nothing.
	read, err := records.ReadEdit(context.Background(), repoport.EditParams{
		Operation: "ran",
		Edit:      settingsEdit,
	})
	if err != nil || !read.Found || read.Read != ledger.SettingsCrossed {
		t.Fatal("rested record read as", read, err)
	}
	view.WithGate(func(h repoport.LedgerHeld[*fileAttempt]) {
		h.Finish(repoport.LedgerFinishParams{
			ID:      "unknown",
			Outcome: done,
		})
	})
	if out, err := records.Freeze(context.Background(), FreezeCommand{Unknown: errors.New("unknown")}); err != nil || out.Retired != nil {
		t.Fatal("retirement", out, err)
	}
}

// Nothing leaves that the journal cannot answer for: the ledger stays full.
func TestALedgerOfUnknownOutcomesStaysFull(t *testing.T) {
	_, records, _ := newRecords(t)
	view, err := records.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	for n := range ledger.Capacity {
		mutate(t, view, strconv.Itoa(n), &fileAttempt{}, ledger.Outcome{})
	}
	if got := mutate(t, view, "next", &fileAttempt{}, done); got != ledger.Exhausted {
		t.Fatal(got)
	}
}

// What stays of a rested record holds no target and no attempt, so that a long
// lifetime keeps the mark and the one failure alone.
func TestARestedRecordKeepsNoTarget(t *testing.T) {
	record := &row[*fileAttempt, *processAttempt]{
		Client:         identity.ClaudeLocal,
		Workspace:      "work",
		Path:           "a/long/path",
		Generation:     3,
		Settled:        true,
		ConnectorScope: true,
		Mutation:       &fileAttempt{},
	}
	kept, ok := record.Rest()
	if !ok || !kept.Rested || kept.Entry().Client != identity.ClaudeLocal || kept.Workspace != "" || kept.Path != "" || kept.Generation != 0 || kept.Mutation != nil {
		t.Fatal(kept, ok)
	}
}

// Each kind of attempt says what of it the journal answers for, and only a
// mutation that never ran keeps its refusal once its record rests.
func TestARestedRecordKeepsOnlyTheRefusalOfAMutationThatNeverRan(t *testing.T) {
	refused := errors.New("refused")
	unstarted := ledger.Process{}
	type fields = row[*fileAttempt, *processAttempt]
	for name, test := range map[string]struct {
		record  fields
		earlier bool
		kept    bool
	}{
		"mutation that never ran": {fields{Mutation: &fileAttempt{unran: true}}, false, true},
		"mutation that ran":       {fields{Mutation: &fileAttempt{}}, false, false},
		"mutation the journal held": {fields{Mutation: &fileAttempt{
			unran:   true,
			earlier: true,
		}}, true, false},
		"command that never started": {fields{Process: &processAttempt{facts: unstarted}}, false, false},
		"command the journal held": {fields{Process: &processAttempt{
			facts:   unstarted,
			earlier: true,
		}}, true, false},
		"record without its attempt": {fields{}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			record := test.record
			record.Settled, record.ConnectorScope, record.Failure = true, true, refused
			if got := record.Entry().Earlier; got != test.earlier {
				t.Fatal("earlier", got)
			}
			kept, ok := record.Rest()
			if !ok || !kept.Rested || (kept.Failure == refused) != test.kept || kept.Failure != nil && !test.kept {
				t.Fatal(kept, ok)
			}
		})
	}
}

func TestForeignOperationKeepsItsIDDuringRecovery(t *testing.T) {
	_, records, claims := newRecords(t)
	view, err := records.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	if got := mutate(t, view, "same", &fileAttempt{}, ledger.Outcome{}); got != ledger.Admitted {
		t.Fatal(got)
	}
	if taken, err := records.ReserveRecovery(t.Context(), identity.ClaudeLocal); err != nil || !taken {
		t.Fatal("foreign unknown operation blocked recovery", taken, err)
	}
	if got := mutate(t, view, "same", &fileAttempt{}, done); got != ledger.Exists {
		t.Fatal("operation ID reused", got)
	}
	if got := mutate(t, view, "fresh", &fileAttempt{}, done); got != ledger.Admitted || len(*claims) != 2 {
		t.Fatal("foreign reservation blocked a fresh write", got, *claims)
	}
	if d, err := records.RecoveryDisposition(t.Context(), repoport.RecoveryDispositionParams{
		Client:   identity.ClaudeLocal,
		Reserved: true,
	}); err != nil || d != ledger.SettledLedger {
		t.Fatal("foreign write disturbed the holder", d, err)
	}
}
