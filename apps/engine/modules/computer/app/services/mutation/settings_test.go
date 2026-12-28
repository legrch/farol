package mutation

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func settingsEngine() Settings {
	return Settings{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer", Gate: func() Gate { return &sync.Mutex{} }, Fallback: &testClock{time.Unix(1, 0)}}
}

// The engine is opened under the authority of the edit's own publication, and
// its refusal comes back as it is.
func TestSettingsOpensUnderTheRequestedPublication(t *testing.T) {
	refusal := errors.New("refused")
	want := connector.Publication{Fence: "2", Generation: "3"}
	var asked connector.Publication
	m := settingsEngine()
	m.Authority = func(_ context.Context, publication connector.Publication) (capability.CurrentOwnerApproval, error) {
		asked = publication
		return nil, refusal
	}
	if out, err := m.Open(context.Background(), "op", 3, want); out != nil || err != refusal || asked != want {
		t.Fatal(out, err, asked)
	}
	m.Authority = func(context.Context, connector.Publication) (capability.CurrentOwnerApproval, error) { return nil, nil }
	if out, err := m.Open(context.Background(), "op", 3, want); out != nil || err == nil {
		t.Fatal("an engine without an approval", out, err)
	}
}

// A rejoin without a journal discloses nothing.
func TestSettingsReadsNothingWithoutAJournal(t *testing.T) {
	if out, err := settingsEngine().Reader("op", 3); out != nil || err == nil {
		t.Fatal(out, err)
	}
}

// The retained observer answers only the exact original identity: an engine
// that cannot observe is classified, and no response is disclosed.
func TestSettingsObserverDisclosesNothingWithoutAResult(t *testing.T) {
	observer := settingsObserver{(*OwnerObserver)(nil)}
	answer, err := observer.Observe(context.Background(), repo.SettingsObservation{OperationID: "op", Workspace: "work", Path: "note.md", Generation: 3})
	if answer != nil || err == nil {
		t.Fatal("answer without a reader", answer, err)
	}
}

// The record keeps the observer for the backend lifetime, so it must be the
// owner engine alone. The execution itself never holds the file text.
func TestSettingsObserverHoldsNoEditText(t *testing.T) {
	service := &OwnerService{}
	if got := (settingsExecution{service}).Observer(); got != (settingsObserver{service}) {
		t.Fatalf("%#v", got)
	}
	if out, err := (settingsExecution{service}).Execute(context.Background(), "work", state.Edit{RelativePath: "note.md", Edits: []state.TextEdit{{OldText: "old", NewText: "new"}}}); out != nil || err == nil {
		t.Fatal("an engine without a selection executed", out, err)
	}
}

func TestSettingsMakesTheExactEditAndObservesWithoutAWriteLease(t *testing.T) {
	f := newOwnerFixture(t)
	hash := strings.Repeat("b", 64)
	receipt := &storeport.MutationReceipt{Operation: "edit", RelativePath: "note.md", Bytes: 3, Replacements: 1, BeforeSHA256: &hash, AfterSHA256: strings.Repeat("c", 64)}
	f.native.run = func(ctx context.Context, r storeport.MutationRequest) (*storeport.MutationReceipt, error) {
		want := state.Edit{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("b", 64), Edits: []state.TextEdit{{OldText: "old", NewText: "new"}}}
		if !reflect.DeepEqual(r.Operation, want) {
			t.Error("another edit", r.Operation)
		}
		return receipt, r.BeforePublish(ctx)
	}
	m := settingsEngine()
	m.Repository, m.Native, m.Digester, m.Clock = f.store, f.native, ownerDigest{}, f.clock
	m.Authority = func(context.Context, connector.Publication) (capability.CurrentOwnerApproval, error) {
		return f.source, nil
	}
	execution, err := m.Open(context.Background(), "owner-operation", 7, connector.Publication{})
	if err != nil {
		t.Fatal(err)
	}
	edit := state.Edit{RelativePath: "note.md", ExpectedSHA256: hash, Edits: []state.TextEdit{{OldText: "old", NewText: "new"}}}
	out, err := execution.Execute(context.Background(), "work", edit)
	if err != nil || out.OperationID != "owner-operation" || out.ComputerGeneration != 7 || out.Phase != "completed" || out.Receipt.Replacements != 1 || f.store.record.Binding().Identity.TaskID != "" {
		t.Fatalf("%#v %v", out, err)
	}
	*out.Receipt.BeforeSHA256 = "caller changed"
	receipt.AfterSHA256 = "native changed"
	f.source.callback = func(func(*authority.Approval) error) error { return errors.New("withdrawn approval") }
	reader, err := m.Reader("owner-operation", 7)
	if err != nil {
		t.Fatal(err)
	}
	for _, observer := range []repo.SettingsObserver{execution.Observer(), reader} {
		out, err = observer.Observe(context.Background(), repo.SettingsObservation{Workspace: "work", Path: "note.md"})
		if err != nil || out.Phase != "completed" || *out.Receipt.BeforeSHA256 != strings.Repeat("b", 64) || out.Receipt.AfterSHA256 != strings.Repeat("c", 64) {
			t.Fatalf("retained copy %#v %v", out, err)
		}
	}
	if f.native.calls != 1 || f.store.admissions != 1 || f.store.saves != 1 {
		t.Fatal("the engine repeated the effect")
	}
}

// What the engine says of a failure is what the edits are told: that none may be
// retried included.
func TestSettingsDisclosesARecordedFailure(t *testing.T) {
	f := newOwnerFixture(t)
	f.native.run = func(context.Context, storeport.MutationRequest) (*storeport.MutationReceipt, error) {
		return nil, authority.Fail("WORKSPACE_MUTATION_CONFLICT", "native-workspace")
	}
	edit := state.Edit{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("b", 64), Edits: []state.TextEdit{{OldText: "old", NewText: "new"}}}
	out, err := (settingsExecution{f.service}).Execute(context.Background(), "work", edit)
	if err != nil || out == nil || out.Phase != "failed" || *out.Failure != (state.OutcomeFailure{Code: "WORKSPACE_MUTATION_CONFLICT", Source: "native-workspace"}) {
		t.Fatalf("%+v %v", out, err)
	}
	// A record that is only prepared has an unknown outcome.
	prepared, err := state.NewPrepared(f.store.record.Binding())
	if err != nil {
		t.Fatal(err)
	}
	f.store.record = prepared
	observer, err := NewOwnerObserver(f.selected, f.store)
	if err != nil {
		t.Fatal(err)
	}
	out, err = settingsObserver{observer}.Observe(context.Background(), repo.SettingsObservation{Workspace: "work", Path: "note.md"})
	if err != nil || out == nil || out.Phase != "outcome_unknown" || *out.Failure != (state.OutcomeFailure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}) {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestSettingsOutcomeKeepsEveryFactOfTheEngine(t *testing.T) {
	var failure *authority.Failure
	for name, err := range map[string]error{"lost": errors.New("lost"), "absent": nil} {
		if out, err := settingsOutcome(nil, err); out != nil || !errors.As(err, &failure) || *failure != (authority.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}) {
			t.Fatal(name, out, err)
		}
	}
	if out, err := settingsOutcome(&OwnerResult{}, authority.Fail("AUTHORITY_EXPIRED", "computer-approval")); out != nil || !errors.As(err, &failure) || *failure != (authority.Failure{Code: "AUTHORITY_EXPIRED", Source: "computer-approval", Retry: "never"}) {
		t.Fatal("classified", out, err)
	}
	before := strings.Repeat("a", 64)
	receipt := Receipt{Operation: "edit", RelativePath: "note.md", Bytes: 7, Replacements: 2, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}
	got, err := settingsOutcome(&OwnerResult{OperationID: "op", WorkspaceID: "work", ComputerGeneration: 3, Phase: "completed", Publication: "durable", Receipt: &receipt}, nil)
	if want := (&state.Outcome{OperationID: "op", WorkspaceID: "work", ComputerGeneration: 3, Phase: "completed", Publication: "durable",
		Receipt: &state.EffectReceipt{Operation: "edit", RelativePath: "note.md", Bytes: 7, Replacements: 2, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("completed %+v %v", got, err)
	}
	asked := state.Asked{OperationID: "op", WorkspaceID: "work", RelativePath: "note.md", ComputerGeneration: 3}
	for retry, answers := range map[string]bool{"never": true, "safe": false, "": false} {
		got, err := settingsOutcome(&OwnerResult{OperationID: "op", WorkspaceID: "work", ComputerGeneration: 3, Phase: "failed", Publication: "memory_only",
			Failure: &Failure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant", Retry: retry}}, nil)
		if err != nil || got.Answers(asked) != answers || answers && *got.Failure != (state.OutcomeFailure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant"}) {
			t.Fatalf("retry %s: %+v %v", retry, got, err)
		}
	}
	// A receipt beside a failure is no completion, whatever the failure says.
	for _, retry := range []string{"never", "safe", ""} {
		got, err := settingsOutcome(&OwnerResult{OperationID: "op", WorkspaceID: "work", ComputerGeneration: 3, Phase: "completed", Publication: "durable",
			Receipt: &receipt, Failure: &Failure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant", Retry: retry}}, nil)
		if err != nil || got.Answers(asked) {
			t.Fatalf("a receipt beside a failure, retry %q: %+v %v", retry, got, err)
		}
	}
}
