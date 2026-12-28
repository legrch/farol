package settings

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func engine() Mutation {
	return Mutation{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer", Fallback: ownerClock{time.Unix(1, 0)}}
}

// The engine is opened under the authority of the edit's own publication, and
// its refusal comes back as it is.
func TestMutationOpensUnderTheRequestedPublication(t *testing.T) {
	refusal := errors.New("refused")
	want := connector.Publication{Fence: "2", Generation: "3"}
	var asked connector.Publication
	m := engine()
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
func TestMutationReadsNothingWithoutAJournal(t *testing.T) {
	if out, err := engine().Reader("op", 3); out != nil || err == nil {
		t.Fatal(out, err)
	}
}

// The retained observer answers only the exact original identity: a contract
// that cannot observe is classified, and no response is disclosed.
func TestRetainedObserverDisclosesNothingWithoutAResult(t *testing.T) {
	observer := retained{contract: mutationct.NewOwnerObservation(nil)}
	answer, err := observer.Observe(context.Background(), repo.SettingsObservation{OperationID: "op", Workspace: "work", Path: "note.md", Generation: 3})
	if answer != nil || err == nil {
		t.Fatal("answer without a reader", answer, err)
	}
}

// The record keeps the observer for the backend lifetime, so it must be the
// owner contract alone. The execution itself never holds the file text.
func TestExecutionObserverHoldsNoEditText(t *testing.T) {
	contract := mutationct.NewOwnerObservation(nil)
	e := execution{retained{contract: contract}}
	if got, ok := e.Observer().(retained); !ok || got != (retained{contract: contract}) {
		t.Fatalf("%#v", e.Observer())
	}
	if out, err := e.Execute(context.Background(), "work", state.Edit{RelativePath: "note.md", Edits: []state.TextEdit{{OldText: "old", NewText: "new"}}}); out != nil || err == nil {
		t.Fatal("an observer executed", out, err)
	}
}

func TestOutcomeKeepsEveryFactOfTheContract(t *testing.T) {
	lost := errors.New("lost")
	if out, err := outcome(nil, lost); out != nil || err != lost {
		t.Fatal(out, err)
	}
	if out, err := outcome(nil, nil); out != nil || err != nil {
		t.Fatal(out, err)
	}
	before := strings.Repeat("a", 64)
	got, err := outcome(&mutationct.OwnerResponse{OperationID: "op", WorkspaceID: "work", ComputerGeneration: 3, Phase: "completed", Publication: "durable",
		Receipt: &mutationct.Receipt{Operation: "edit", RelativePath: "note.md", Bytes: 7, Replacements: 2, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}}, nil)
	if want := (&state.Outcome{OperationID: "op", WorkspaceID: "work", ComputerGeneration: 3, Phase: "completed", Publication: "durable",
		Receipt: &state.EffectReceipt{Operation: "edit", RelativePath: "note.md", Bytes: 7, Replacements: 2, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("completed %+v %v", got, err)
	}
	asked := state.Asked{OperationID: "op", WorkspaceID: "work", RelativePath: "note.md", ComputerGeneration: 3}
	for retry, answers := range map[string]bool{"never": true, "safe": false} {
		got, err := outcome(&mutationct.OwnerResponse{OperationID: "op", WorkspaceID: "work", ComputerGeneration: 3, Phase: "failed", Publication: "memory_only",
			Failure: &mutationct.OutcomeFailure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant", Retry: retry}}, nil)
		if err != nil || got.Answers(asked) != answers || answers && *got.Failure != (state.OutcomeFailure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant"}) {
			t.Fatalf("retry %s: %+v %v", retry, got, err)
		}
	}
	// A receipt beside a failure is no completion, whatever the failure says.
	for _, retry := range []string{"never", "safe", ""} {
		got, err := outcome(&mutationct.OwnerResponse{OperationID: "op", WorkspaceID: "work", ComputerGeneration: 3, Phase: "completed", Publication: "durable",
			Receipt: &mutationct.Receipt{Operation: "edit", RelativePath: "note.md", Bytes: 7, Replacements: 2, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)},
			Failure: &mutationct.OutcomeFailure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant", Retry: retry}}, nil)
		if err != nil || got.Answers(asked) {
			t.Fatalf("a receipt beside a failure, retry %q: %+v %v", retry, got, err)
		}
	}
}

func TestQualifiedNeedsAnIdentifiedRootAndEveryWriteOwner(t *testing.T) {
	complete := capability.MutationOwners{Repository: struct{ repo.MutationRepository }{}, Native: struct{ store.MutableWorkspace }{}, Digester: struct{ client.MutationDigester }{}}
	if err := Qualified("profile", "owner", "computer", complete); err != nil {
		t.Fatal(err)
	}
	repository, native, digester := complete, complete, complete
	repository.Repository, native.Native, digester.Digester = nil, nil, nil
	for name, err := range map[string]error{
		"profile":    Qualified("", "owner", "computer", complete),
		"owner":      Qualified("profile", "", "computer", complete),
		"computer":   Qualified("profile", "owner", "", complete),
		"repository": Qualified("profile", "owner", "computer", repository),
		"native":     Qualified("profile", "owner", "computer", native),
		"digester":   Qualified("profile", "owner", "computer", digester),
	} {
		if !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Fatal(name, err)
		}
	}
}

type retiringOwner struct {
	busy  bool
	cause error
	steps []string
}

func (o *retiringOwner) FreezeParent(context.Context, selftestsvc.FreezeParentCommand) (*selftestsvc.FreezeParentResult, error) {
	o.steps = append(o.steps, "parent")
	return &selftestsvc.FreezeParentResult{Busy: o.busy}, nil
}

func (o *retiringOwner) Freeze(_ context.Context, cmd operationsvc.FreezeCommand) (*operationsvc.FreezeResult, error) {
	o.steps = append(o.steps, "ledger")
	if o.cause != nil {
		return nil, o.cause
	}
	if cmd.Unconfirmed {
		return &operationsvc.FreezeResult{Retired: cmd.Unknown}, nil
	}
	return &operationsvc.FreezeResult{}, nil
}

type unconfirmedParent struct {
	err error
	out *selftestsvc.FreezeParentResult
}

func (p unconfirmedParent) FreezeParent(context.Context, selftestsvc.FreezeParentCommand) (*selftestsvc.FreezeParentResult, error) {
	return p.out, p.err
}

// The parent admission closes before the ledger is judged, a busy parent keeps
// the outcome unknown under its own code and a ledger refusal comes back.
func TestRetireClosesTheParentBeforeTheLedger(t *testing.T) {
	ctx := context.Background()
	idle := &retiringOwner{}
	if err := Retire(ctx, idle, idle); err != nil || !reflect.DeepEqual(idle.steps, []string{"parent", "ledger"}) {
		t.Fatal(err, idle.steps)
	}
	busy := &retiringOwner{busy: true}
	var failure *mutationct.Failure
	if err := Retire(ctx, busy, busy); !errors.As(err, &failure) || *failure != (mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}) {
		t.Fatal(err)
	}
	broken := &retiringOwner{cause: errors.New("cause")}
	if err := Retire(ctx, broken, broken); err != broken.cause {
		t.Fatal(err)
	}
	// A parent that did not confirm its closure never retires clean, and the
	// ledger still closes.
	for name, parent := range map[string]unconfirmedParent{"no answer": {}, "failed": {errors.New("cause"), nil},
		"failed idle": {errors.New("cause"), &selftestsvc.FreezeParentResult{}}} {
		ledger := &retiringOwner{}
		if err := Retire(ctx, parent, ledger); !errors.As(err, &failure) || !reflect.DeepEqual(ledger.steps, []string{"ledger"}) {
			t.Fatal(name, err, ledger.steps)
		}
	}
}
