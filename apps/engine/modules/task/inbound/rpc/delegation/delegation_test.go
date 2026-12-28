package delegation

// Real contracts, service and admission owner over a CPU journal and provider.
// Nothing here opens storage, launches a host or qualifies an account.
import (
	"context"
	"errors"
	"fmt"
	"testing"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	admissionct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/admission"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	observationct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/observation"
	progress "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

type delegationTestJournal struct {
	repo.AdmissionJournal // what no test here reaches
	snapshot              *repo.Snapshot
	operations            map[string]repo.Operation
	afterFinish           func()
}

func (j *delegationTestJournal) Lookup(_ context.Context, id string) (*repo.Operation, error) {
	op, ok := j.operations[id]
	if !ok {
		return nil, nil
	}
	return &op, nil
}
func (j *delegationTestJournal) Read(_ context.Context, id string) (*repo.Snapshot, error) {
	if j.snapshot == nil {
		return nil, nil
	}
	if j.snapshot.Task.ID != id {
		return nil, task.ErrNotFound
	}
	out := *j.snapshot
	return &out, nil
}
func (j *delegationTestJournal) Admit(_ context.Context, i task.Intent, _ uint64, prepared task.Task) (*repo.Admission, error) {
	if op, ok := j.operations[i.OperationID]; ok {
		return &repo.Admission{Operation: op, Snapshot: *j.snapshot}, nil
	}
	if j.snapshot == nil {
		j.snapshot = &repo.Snapshot{}
	}
	j.snapshot.Task, j.snapshot.Pending = prepared, i.OperationID
	j.snapshot.Revision++
	op := repo.Operation{Intent: i, Receipt: task.Receipt{State: task.Uncertain}}
	j.operations[i.OperationID] = op
	return &repo.Admission{Operation: op, Snapshot: *j.snapshot, Claimed: true}, nil
}
func (j *delegationTestJournal) Progress(_ context.Context, id string, ref task.Reference) error {
	op := j.operations[id]
	op.Lineage = ref
	j.operations[id] = op
	return nil
}
func (j *delegationTestJournal) Finish(_ context.Context, id string, r task.Receipt, next task.Task) error {
	op := j.operations[id]
	op.Receipt, op.Settled = r, true
	j.operations[id] = op
	j.snapshot.Task, j.snapshot.Pending = next, ""
	j.snapshot.Revision++
	if j.afterFinish != nil {
		j.afterFinish()
	}
	return nil
}
func (j *delegationTestJournal) Observe(_ context.Context, _ repo.Snapshot, next task.Task) error {
	j.snapshot.Task = next
	j.snapshot.Revision++
	if next.Lifecycle.Terminal() {
		op := j.operations[next.DispatchID]
		op.Receipt.Lifecycle, op.Receipt.Result = next.Lifecycle, next.Result
		j.operations[next.DispatchID] = op
	}
	return nil
}
func (*delegationTestJournal) Fenced() bool     { return false }
func (*delegationTestJournal) Unreadable() bool { return false }
func (j *delegationTestJournal) Invalidate(context.Context, repo.Snapshot) error {
	j.snapshot.Task.Admission.State = task.AdmissionRevoked
	j.snapshot.Revision++
	return nil
}

// The provider keeps what it was asked to do, so a test can tell which task,
// action and dispatch the adapter passed on.
type delegationTestProvider struct {
	binding    task.Binding
	dispatched []client.Dispatch
	contexts   []context.Context
	turns      int
	// The initiating parent can leave while the effect is in flight.
	withdrawn     bool
	afterDispatch func()
}

func (p *delegationTestProvider) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return p.binding, nil
}
func (*delegationTestProvider) Recheck(context.Context, task.Binding) error { return nil }
func (p *delegationTestProvider) RecheckParent(context.Context, task.Parent) error {
	if p.withdrawn {
		return task.ErrState
	}
	return nil
}
func (*delegationTestProvider) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{Create: true, Continue: true, Resume: true, Message: true}, nil
}
func (p *delegationTestProvider) DispatchObserved(ctx context.Context, d client.Dispatch, record func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	p.dispatched, p.contexts = append(p.dispatched, d), append(p.contexts, ctx)
	ref := d.Intent.Expected
	if d.Intent.Action != task.Message {
		p.turns++
		ref = task.Reference{ThreadID: "thread", TurnID: fmt.Sprintf("turn-%d", p.turns)}
		if p.binding.Provider == task.Claude {
			ref = task.Reference{SessionID: "session", InvocationID: d.Intent.OperationID}
		}
	}
	if err := record(ref); err != nil {
		return task.Receipt{}, err
	}
	if p.afterDispatch != nil {
		p.afterDispatch()
	}
	return task.Receipt{State: task.Known, Reference: ref, Lifecycle: task.Running}, nil
}
func (p *delegationTestProvider) Observe(_ context.Context, _ task.Binding, ref task.Reference) (client.Observation, error) {
	return client.Observation{Reference: ref, Lifecycle: task.Completed, Result: fmt.Sprintf("result %d", p.turns)}, nil
}

type delegationTestFixture struct {
	journal  *delegationTestJournal
	provider *delegationTestProvider
	owner    *taskrepo.Owner
	parent   controlct.Parent
}

func delegationTestSetup(t *testing.T, provider task.Provider) *delegationTestFixture {
	t.Helper()
	binding := task.Binding{Provider: provider, ProfileID: "profile", HostID: "host", ProjectID: "project", WorkspaceID: "workspace", Project: task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}, Writer: task.Root{Path: "/fixture/writer", Device: "3", Inode: "4", GitCommonDirectory: "/fixture/project/.git"}, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: "digest"}
	journal := &delegationTestJournal{operations: map[string]repo.Operation{}}
	owner, err := taskrepo.New(journal, "task")
	if err != nil {
		t.Fatal(err)
	}
	return &delegationTestFixture{journal: journal, provider: &delegationTestProvider{binding: binding}, owner: owner, parent: controlct.Parent{ThreadID: "parent", TurnID: "parent-turn"}}
}

// selected composes one turn the way Root does.
func (f *delegationTestFixture) selected(t *testing.T, epoch uint64) Selected {
	t.Helper()
	route, err := f.owner.Select(task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: epoch, ParticipantID: "participant", TurnID: fmt.Sprintf("turn-%d", epoch)})
	if err != nil {
		t.Fatal(err)
	}
	service, err := tasksvc.NewOwned(route, f.provider, map[task.Provider]client.Provider{f.provider.binding.Provider: f.provider}, nil, intent.Fingerprint, progress.NewProgress)
	if err != nil {
		t.Fatal(err)
	}
	admission, err := admissioncap.New(route, route.Selection())
	if err != nil {
		t.Fatal(err)
	}
	control, err := controlct.New(service)
	if err != nil {
		t.Fatal(err)
	}
	observation, err := observationct.New(service)
	if err != nil {
		t.Fatal(err)
	}
	return Selected{Admission: admissionct.New(admission), Control: control, Observation: observation, Scope: route.Selection(), Binding: f.provider.binding, Parent: f.parent}
}

func delegationTestNew(t *testing.T, selected Selected) *Ingress {
	t.Helper()
	g, err := NewIngress(selected)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// delegationTestComposed expects what refuses the composition of a turn: Task's
// own profile refusal, never the adapter's.
func delegationTestComposed(t *testing.T, err error, code string) {
	t.Helper()
	var composed *profilesvc.Failure
	var served *Failure
	if !errors.As(err, &composed) || errors.As(err, &served) || composed.Code != code || err.Error() != code {
		t.Fatalf("error=%v want=%s", err, code)
	}
}

// delegationTestFailure expects what refuses a request.
func delegationTestFailure(t *testing.T, err error, code string) {
	t.Helper()
	var failure *Failure
	if !errors.As(err, &failure) || failure.Code != code || err.Error() != code {
		t.Fatalf("error=%v want=%s", err, code)
	}
}
