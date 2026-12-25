package settings

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// settingsPorts records what one adapter call reached.
type settingsPorts struct {
	calls []string
	edit  ledger.Edit
	early ledger.Refusal
	read  repo.SettingsRecord
}

func (p *settingsPorts) CheckEdit(context.Context) (ledger.Refusal, error) {
	p.calls = append(p.calls, "check")
	return p.early, nil
}
func (p *settingsPorts) AdmitEdit(_ context.Context, _ string, edit ledger.Edit) (ledger.Refusal, repo.SettingsAdmission, error) {
	p.calls, p.edit = append(p.calls, "admit"), edit
	return ledger.Admitted, p, nil
}
func (p *settingsPorts) Finish(_ context.Context, outcome ledger.Outcome, observer repo.SettingsObserver) {
	if outcome.Settled && observer == nil {
		p.calls = append(p.calls, "settled")
		return
	}
	p.calls = append(p.calls, "unsettled")
}
func (p *settingsPorts) ReadEdit(_ context.Context, _ string, edit ledger.Edit) (repo.SettingsRecord, error) {
	p.calls, p.edit = append(p.calls, "read"), edit
	return p.read, nil
}
func (p *settingsPorts) SettleEdit(context.Context, string, ledger.Edit) error { return nil }

func (p *settingsPorts) adapter() Mutation {
	return Mutation{Ledger: p, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer",
		Renew: func(context.Context) error { p.calls = append(p.calls, "renew"); return nil },
		Authority: func(context.Context, wire.ComputerAuthorityPublication) (capability.CurrentOwnerApproval, error) {
			p.calls = append(p.calls, "authority")
			return nil, &mutationct.Failure{Code: "AUTHORITY_PATH_DENIED"}
		}}
}

func refusedCode(err error) string {
	failure, _ := err.(*mutationct.Failure)
	if failure == nil {
		return ""
	}
	return failure.Code + " " + failure.Source + " " + failure.Retry
}

const invalidEdit = "COMPUTER_INVALID_REQUEST contract never"

// Each bound is judged on its side of the approval renewal, and a refusal
// after the admission settles the record.
func TestMutationEditJudgesItsBoundsInOrder(t *testing.T) {
	in := routeEdit()
	large := wire.ComputerTextEdit{OldText: "old", NewText: strings.Repeat("n", 200*1024)}
	for _, test := range []struct {
		name, code string
		change     func(*wire.ComputerSettingsEditRequest)
		calls      []string
	}{
		{"no edits", invalidEdit, func(r *wire.ComputerSettingsEditRequest) { r.Edits = []wire.ComputerTextEdit{} }, nil},
		{"shape", invalidEdit, func(r *wire.ComputerSettingsEditRequest) { r.WorkspaceId = "" }, nil},
		{"encoded size", invalidEdit, func(r *wire.ComputerSettingsEditRequest) {
			r.Edits = []wire.ComputerTextEdit{large, large, large}
		}, []string{"check", "renew"}},
		{"generation", invalidEdit, func(r *wire.ComputerSettingsEditRequest) { r.Publication.Generation = "9007199254740992" }, []string{"check", "renew"}},
		{"authority", "AUTHORITY_PATH_DENIED  ", func(*wire.ComputerSettingsEditRequest) {}, []string{"check", "renew", "admit", "authority", "settled"}},
	} {
		ports, request := &settingsPorts{}, in
		test.change(&request)
		out, err := ports.adapter().Edit(context.Background(), "op", request)
		if out != nil || refusedCode(err) != test.code || !slices.Equal(ports.calls, test.calls) {
			t.Fatal(test.name, out, err, ports.calls)
		}
	}
	ports := &settingsPorts{}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ports.adapter().Edit(cancelled, "op", in); refusedCode(err) != invalidEdit {
		t.Fatal("cancelled edit", err)
	}
	if _, err := ports.adapter().Edit(context.Background(), "", in); refusedCode(err) != invalidEdit {
		t.Fatal("edit without an operation", err)
	}
	if _, err := (Mutation{}).Edit(context.Background(), "op", in); refusedCode(err) != invalidEdit || len(ports.calls) != 0 {
		t.Fatal("zero adapter edited", err, ports.calls)
	}
}

func TestMutationObserveRefusesInTheWireTerms(t *testing.T) {
	observation := wire.ComputerSettingsMutationRead{OperationId: routeOperation, WorkspaceId: routeWorkspace, RelativePath: "note.md", ComputerGeneration: "3"}
	ports := &settingsPorts{read: repo.SettingsRecord{Found: true, Read: ledger.SettingsPending}}
	if out, err := ports.adapter().Observe(context.Background(), observation); out != nil || refusedCode(err) != "COMPUTER_MUTATION_IN_PROGRESS operation-store never" {
		t.Fatal("pending", out, err)
	}
	if ports.edit != (ledger.Edit{Workspace: routeWorkspace, Path: "note.md", Generation: 3}) {
		t.Fatal("observed another identity", ports.edit)
	}
	ports.read = repo.SettingsRecord{Found: true, Read: ledger.SettingsCrossed}
	if _, err := ports.adapter().Observe(context.Background(), observation); refusedCode(err) != invalidEdit {
		t.Fatal("crossed", err)
	}
	// A rejoin without a journal discloses nothing.
	ports.read = repo.SettingsRecord{}
	if out, err := ports.adapter().Observe(context.Background(), observation); out != nil || err == nil {
		t.Fatal("rejoin without a journal", out, err)
	}
	ports.calls = nil
	wrong := observation
	wrong.ComputerGeneration = "9007199254740992"
	for _, in := range []wire.ComputerSettingsMutationRead{wrong, {}} {
		if _, err := ports.adapter().Observe(context.Background(), in); refusedCode(err) != invalidEdit {
			t.Fatal("open read", err)
		}
	}
	if _, err := (Mutation{}).Observe(context.Background(), observation); refusedCode(err) != invalidEdit || len(ports.calls) != 0 {
		t.Fatal("zero adapter observed", err, ports.calls)
	}
}

func TestMutationWireOfADispatchedDelivery(t *testing.T) {
	in := routeEdit()
	request := delivery.EditInput{WorkspaceID: routeWorkspace, Authority: publicationFromWire(in.Publication),
		Operation: delivery.Edit{RelativePath: "note.md", ExpectedSHA256: in.ExpectedSHA256, Edits: []delivery.TextEdit{{OldText: "old", NewText: "new"}}}}
	if got := EditToWire(request); !reflect.DeepEqual(got, in) {
		t.Fatalf("%+v", got)
	}
	got := ReadToWire(delivery.Selection{OperationID: routeOperation, ComputerGeneration: 3}, delivery.Observation{WorkspaceID: routeWorkspace, RelativePath: "note.md"})
	if got != (wire.ComputerSettingsMutationRead{OperationId: routeOperation, WorkspaceId: routeWorkspace, RelativePath: "note.md", ComputerGeneration: "3"}) {
		t.Fatalf("%+v", got)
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
// owner contract alone, without the request that holds the file text.
func TestExecutionObserverHoldsNoEditText(t *testing.T) {
	contract := mutationct.NewOwnerObservation(nil)
	e := execution{retained: retained{contract: contract}, operation: "op", generation: 3,
		request: mutationct.OwnerRequest{WorkspaceID: "work", Operation: mutationct.Edit{RelativePath: "note.md", Edits: []mutationct.TextEdit{{OldText: "old", NewText: "new"}}}}}
	if got, ok := e.Observer().(retained); !ok || got != (retained{contract: contract}) {
		t.Fatalf("%#v", e.Observer())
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
