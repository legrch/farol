package task

// These providers and atomic in-memory journals prove application policy only.
// They do not qualify durable filesystem publication, a native host or a provider.
// CPU policy fixtures: real Task Service/Owner and atomic memory journal; no
// native persistence, CLI/provider operation or actual parent Chat qualification.

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/modules/task/app/ports/peer"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	task "github.com/legrch/farol/modules/task/domain/task"
	providerclient "github.com/legrch/farol/modules/task/infra/clients/provider"
	"github.com/legrch/farol/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/modules/task/infra/repos/task"
)

var ctx = context.Background()

type fakeJournal struct {
	mu                                               sync.Mutex
	tasks                                            map[string]repo.Snapshot
	ops                                              map[string]repo.Operation
	lineage                                          map[string]task.Reference
	failAdmit, failFinish, failObserve, failProgress bool
}

func journal() *fakeJournal {
	return &fakeJournal{tasks: map[string]repo.Snapshot{}, ops: map[string]repo.Operation{}, lineage: map[string]task.Reference{}}
}
func (j *fakeJournal) Lookup(_ context.Context, id string) (*repo.Operation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	op, ok := j.ops[id]
	if !ok {
		return nil, nil
	}
	return &op, nil
}
func (j *fakeJournal) Read(_ context.Context, id string) (*repo.Snapshot, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	s, ok := j.tasks[id]
	if !ok {
		return nil, nil
	}
	return &s, nil
}
func (j *fakeJournal) Admit(_ context.Context, i task.Intent, revision uint64, initial task.Task) (*repo.Admission, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if op, ok := j.ops[i.OperationID]; ok {
		return &repo.Admission{Operation: op, Snapshot: j.tasks[i.TaskID]}, nil
	}
	snapshot, exists := j.tasks[i.TaskID]
	if (i.Action == task.Create && exists) || (i.Action != task.Create && !exists) || snapshot.Revision != revision {
		return nil, task.ErrConflict
	}
	if snapshot.Pending != "" {
		return nil, task.ErrUnknown
	}
	if !exists {
		snapshot.Task = initial
	}
	snapshot.Task.Admission = initial.Admission
	snapshot.Pending = i.OperationID
	snapshot.Revision++
	op := repo.Operation{Intent: i, Receipt: task.Receipt{State: task.Uncertain}}
	j.ops[i.OperationID] = op
	j.tasks[i.TaskID] = snapshot
	if j.failAdmit {
		return nil, errors.New("lost admit acknowledgement")
	}
	return &repo.Admission{Operation: op, Snapshot: snapshot, Claimed: true}, nil
}
func (j *fakeJournal) Progress(_ context.Context, id string, ref task.Reference) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	op := j.ops[id]
	s := j.tasks[op.Intent.TaskID]
	if s.Pending != id || !j.lineage[id].Extend(ref, op.Intent.Binding.Provider) {
		return task.ErrIdentity
	}
	j.lineage[id] = ref
	op.Lineage = ref
	j.ops[id] = op
	if j.failProgress {
		return errors.New("lost progress acknowledgement")
	}
	return nil
}
func (j *fakeJournal) Finish(_ context.Context, id string, r task.Receipt, next task.Task) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	op := j.ops[id]
	s := j.tasks[op.Intent.TaskID]
	if s.Pending != id || op.Settled {
		return task.ErrConflict
	}
	if r.State == task.Known && op.Intent.Action != task.Deliver && !j.lineage[id].Extend(r.Reference, op.Intent.Binding.Provider) {
		return task.ErrIdentity
	}
	op.Receipt = r
	op.Settled = true
	s.Task = next
	s.Pending = ""
	s.Revision++
	j.ops[id] = op
	j.tasks[next.ID] = s
	if j.failFinish {
		return errors.New("lost finish acknowledgement")
	}
	return nil
}
func (j *fakeJournal) Observe(_ context.Context, before repo.Snapshot, next task.Task) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.tasks[next.ID]
	if j.failObserve || s.Revision != before.Revision || s.Pending != "" || s.Task.Reference != next.Reference {
		return task.ErrConflict
	}
	s.Task = next
	s.Revision++
	j.tasks[next.ID] = s
	if next.Lifecycle.Terminal() {
		op := j.ops[next.DispatchID]
		op.Receipt.Lifecycle, op.Receipt.Result = next.Lifecycle, next.Result
		j.ops[next.DispatchID] = op
	}
	return nil
}

type fakeAuthority struct {
	parentDenied   bool
	mu             sync.Mutex
	binding        task.Binding
	denied         bool
	checks, denyAt int
}

func binding(p task.Provider) task.Binding {
	return task.Binding{Provider: p, ProfileID: "dev", HostID: "host-A", ProjectID: "project", WorkspaceID: "writer", Project: task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}, Writer: task.Root{Path: "/fixture/writer", Device: "1", Inode: "3", GitCommonDirectory: "/fixture/project/.git"}, ModelAlias: "selected", Model: "installed-model", Effort: "high", ConfigDigest: "config-A"}
}
func (a *fakeAuthority) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.binding, nil
}
func (a *fakeAuthority) Recheck(context.Context, task.Binding) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.checks++
	if a.denied || (a.denyAt > 0 && a.checks >= a.denyAt) {
		return task.ErrState
	}
	return nil
}

type fakeProvider struct {
	calls, reads        int
	caps                task.Capabilities
	receipt             task.Receipt
	dispatchErr         error
	observation         client.Observation
	progress            []task.Reference
	ignoreProgressError bool
	dispatch            func(func(task.Reference) error)
}

func (p *fakeProvider) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return p.caps, nil
}
func (p *fakeProvider) Dispatch(_ context.Context, _ client.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	p.calls++
	if p.dispatch != nil {
		p.dispatch(progress)
	}
	for _, r := range p.progress {
		if err := progress(r); err != nil && !p.ignoreProgressError {
			return task.Receipt{}, err
		}
	}
	return p.receipt, p.dispatchErr
}
func (p *fakeProvider) Observe(context.Context, task.Binding, task.Reference) (client.Observation, error) {
	p.reads++
	return p.observation, nil
}

type fakeDelivery struct {
	calls   int
	err     error
	receipt task.Receipt
	parent  task.Parent
}

func (d *fakeDelivery) Send(_ context.Context, p task.Parent, _ string, _ task.Reference, _ string) (task.Receipt, error) {
	d.calls++
	d.parent = p
	return d.receipt, d.err
}
func setup(p task.Provider) (*Service, *fakeJournal, *fakeAuthority, *fakeProvider, *fakeDelivery) {
	ref := reference(p, "turn-1")
	provider := &fakeProvider{caps: task.Capabilities{Create: true, Continue: p == task.Codex, Resume: p == task.Claude, Message: p == task.Codex, Cancel: p == task.Codex}, receipt: task.Receipt{State: task.Known, Reference: ref, Lifecycle: task.Running}, observation: client.Observation{Reference: ref, Lifecycle: task.Completed, Result: "final"}}
	j := journal()
	a := &fakeAuthority{binding: binding(p)}
	d := &fakeDelivery{receipt: task.Receipt{State: task.Known, Reference: ref}}
	return newService(j, a, map[task.Provider]client.Provider{p: provider}, d), j, a, provider, d
}
func reference(p task.Provider, turn string) task.Reference {
	if p == task.Codex {
		return task.Reference{ThreadID: "thread", TurnID: turn}
	}
	invocation := turn
	if turn == "turn-1" {
		invocation = "create-1"
	}
	if turn == "turn-2" {
		invocation = "follow-up"
	}
	return task.Reference{SessionID: "session", InvocationID: invocation}
}
func request(p task.Provider) CreateCommand {
	return CreateCommand{OperationID: "create-1", TaskID: "task-1", Message: "bounded task", Selection: task.Selection{Provider: p, ProjectID: "project", WorkspaceID: "writer", ModelAlias: "selected", Effort: "high"}, Parent: task.Parent{ThreadID: "parent", TurnID: "parent-turn"}}
}
func create(t *testing.T, s *Service, p task.Provider) {
	t.Helper()
	r, err := s.Create(ctx, request(p))
	if err != nil || r.Receipt.State != task.Known {
		t.Fatalf("create: %+v %v", r, err)
	}
}
func complete(t *testing.T, s *Service) {
	t.Helper()
	r, err := s.Result(ctx, ResultQuery{"task-1"})
	if err != nil || !r.Retained || r.Text != "final" {
		t.Fatalf("result: %+v %v", r, err)
	}
}
func TestCreateRetainsExactBindingAndReplaysWithoutProvider(t *testing.T) {
	for _, p := range []task.Provider{task.Codex, task.Claude} {
		t.Run(string(p), func(t *testing.T) {
			s, j, a, f, _ := setup(p)
			create(t, s, p)
			a.binding.Model = "different-current-model"
			create(t, s, p)
			snapshot, _ := j.Read(ctx, "task-1")
			if f.calls != 1 || snapshot.Task.Binding.Model != "installed-model" || snapshot.Task.Parent.ThreadID != "parent" {
				t.Fatal("binding/replay changed")
			}
			req := request(p)
			req.Message = "changed"
			if _, err := s.Create(ctx, req); !errors.Is(err, task.ErrConflict) {
				t.Fatal(err)
			}
		})
	}
}
func TestLostAcknowledgementsNeverDispatchAgain(t *testing.T) {
	for _, window := range []string{"admit", "dispatch", "finish"} {
		t.Run(window, func(t *testing.T) {
			s, j, a, f, _ := setup(task.Codex)
			switch window {
			case "admit":
				j.failAdmit = true
			case "dispatch":
				f.dispatchErr = errors.New("lost provider acknowledgement")
			case "finish":
				j.failFinish = true
			}
			_, _ = s.Create(ctx, request(task.Codex))
			calls := f.calls
			reconnect := newService(j, a, map[task.Provider]client.Provider{task.Codex: f}, nil)
			r, err := reconnect.Create(ctx, request(task.Codex))
			if err != nil {
				t.Fatal(err)
			}
			want := task.Uncertain
			if window == "finish" {
				want = task.Known
			}
			if r.Receipt.State != want || f.calls != calls {
				t.Fatalf("replay %+v calls=%d", r, f.calls)
			}
			req := request(task.Codex)
			req.OperationID = "different-key"
			_, _ = reconnect.Create(ctx, req)
			if f.calls != calls {
				t.Fatal("fresh key duplicated task")
			}
		})
	}
}
func TestConcurrentClaimHasOneWinner(t *testing.T) {
	j := journal()
	intent := task.Intent{OperationID: "op", TaskID: "task", Digest: "digest", Action: task.Create, Binding: binding(task.Codex)}
	initial := task.Task{ID: "task"}
	wins := 0
	var mu sync.Mutex
	var wg sync.WaitGroup
	for n := 0; n < 24; n++ {
		wg.Go(func() {
			a, err := j.Admit(ctx, intent, 0, initial)
			if err != nil {
				t.Error(err)
			}
			if a.Claimed {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if wins != 1 {
		t.Fatal(wins)
	}
}
func TestUnsupportedAndWrongProviderControlHaveNoEffect(t *testing.T) {
	s, _, _, f, _ := setup(task.Claude)
	create(t, s, task.Claude)
	for _, action := range []task.Action{task.Message, task.Cancel, task.Continue} {
		_, err := s.Control(ctx, ControlCommand{"control-" + string(action), "task-1", "follow-up", action})
		if err == nil {
			t.Fatal(action)
		}
	}
	if f.calls != 1 {
		t.Fatal(f.calls)
	}
	_, err := s.Control(ctx, ControlCommand{"resume", "task-1", "follow-up", task.Resume})
	if !errors.Is(err, task.ErrState) {
		t.Fatal(err)
	}
}
func TestContinuationMustKeepSessionAndChangeTurn(t *testing.T) {
	for _, p := range []task.Provider{task.Codex, task.Claude} {
		t.Run(string(p), func(t *testing.T) {
			s, j, _, f, _ := setup(p)
			create(t, s, p)
			complete(t, s)
			action := task.Continue
			if p == task.Claude {
				action = task.Resume
			}
			f.receipt.Reference = reference(p, "turn-2")
			r, err := s.Control(ctx, ControlCommand{"follow-up", "task-1", "next message", action})
			if err != nil || r.Receipt.State != task.Known {
				t.Fatalf("%+v %v", r, err)
			}
			snapshot, _ := j.Read(ctx, "task-1")
			if snapshot.Task.Reference != reference(p, "turn-2") || snapshot.Task.DispatchID != "follow-up" || snapshot.Task.Result != "" {
				t.Fatal(snapshot)
			}
			// Repeat the earlier create/result receipt after a later turn: historical proof.
			create(t, s, p)
			if f.calls != 2 {
				t.Fatal(f.calls)
			}
		})
	}
	for _, ref := range []task.Reference{{ThreadID: "foreign", TurnID: "turn-2"}, {ThreadID: "thread", TurnID: "turn-1"}} {
		s, _, _, f, _ := setup(task.Codex)
		create(t, s, task.Codex)
		complete(t, s)
		f.receipt.Reference = ref
		r, err := s.Control(ctx, ControlCommand{"follow-up", "task-1", "next", task.Continue})
		if err != nil || r.Receipt.State != task.Uncertain {
			t.Fatalf("%+v %v", r, err)
		}
		_, err = s.Control(ctx, ControlCommand{"new-key", "task-1", "next", task.Continue})
		if !errors.Is(err, task.ErrUnknown) || f.calls != 2 {
			t.Fatal(err, f.calls)
		}
	}
}
func TestCancelAcknowledgementIsNotTerminal(t *testing.T) {
	s, _, _, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	f.receipt.CancelRequested = true
	r, err := s.Control(ctx, ControlCommand{"cancel", "task-1", "", task.Cancel})
	if err != nil || !r.Receipt.CancelRequested {
		t.Fatal(r, err)
	}
	f.observation.Lifecycle = task.Running
	f.observation.Result = ""
	status, err := s.Status(ctx, StatusQuery{"task-1"})
	if err != nil || status.Task.Lifecycle != task.Running || !status.Task.CancelRequested {
		t.Fatal(status, err)
	}
	f.observation.Lifecycle = task.Interrupted
	result, err := s.Result(ctx, ResultQuery{"task-1"})
	if err != nil || result.Lifecycle != task.Interrupted || !result.Retained {
		t.Fatal(result, err)
	}
}
func TestMessageMustAcknowledgeExactActiveTurn(t *testing.T) {
	s, _, _, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	f.receipt.Reference.TurnID = "foreign"
	r, err := s.Control(ctx, ControlCommand{"steer", "task-1", "adjust task", task.Message})
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
	_, err = s.Control(ctx, ControlCommand{"another-steer", "task-1", "adjust task", task.Message})
	if !errors.Is(err, task.ErrUnknown) || f.calls != 2 {
		t.Fatal(err, f.calls)
	}
}
func TestAuthorityRevocationBeforeEffectAndBeforeDisclosure(t *testing.T) {
	for _, denyAt := range []int{1, 2, 3} {
		t.Run(string(rune('0'+denyAt)), func(t *testing.T) {
			s, _, a, f, _ := setup(task.Codex)
			a.denyAt = denyAt
			_, _ = s.Create(ctx, request(task.Codex))
			if f.calls != 0 {
				t.Fatal("effect after authority loss")
			}
		})
	}
	s, _, a, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	a.denied = true
	_, err := s.Result(ctx, ResultQuery{"task-1"})
	if err == nil || f.reads != 0 {
		t.Fatal("disclosed revoked task")
	}
}
func TestObserveRejectsForeignTurnAndDoesNotPersistFalseTerminal(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	f.observation.Reference.TurnID = "foreign"
	_, err := s.Result(ctx, ResultQuery{"task-1"})
	if !errors.Is(err, task.ErrIdentity) {
		t.Fatal(err)
	}
	snapshot, _ := j.Read(ctx, "task-1")
	if snapshot.Task.Lifecycle != task.Running {
		t.Fatal(snapshot)
	}
}
func TestTerminalResultPersistsAcrossServiceReconnect(t *testing.T) {
	s, j, a, f, _ := setup(task.Claude)
	create(t, s, task.Claude)
	complete(t, s)
	reconnect := newService(j, a, nil, nil)
	r, err := reconnect.Result(ctx, ResultQuery{"task-1"})
	if err != nil || !r.Retained || f.reads != 1 {
		t.Fatal(r, err, f.reads)
	}
}
func TestResultPersistenceLossRemainsUnknown(t *testing.T) {
	s, j, _, _, _ := setup(task.Codex)
	create(t, s, task.Codex)
	j.failObserve = true
	_, err := s.Result(ctx, ResultQuery{"task-1"})
	if !errors.Is(err, task.ErrUnknown) {
		t.Fatal(err)
	}
}
func TestDeliveryIsSeparateFromCompletionAndLostAckCannotResend(t *testing.T) {
	s, j, a, f, d := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	if d.calls != 0 {
		t.Fatal("completion delivered implicitly")
	}
	d.err = errors.New("lost parent acknowledgement")
	r, err := s.Deliver(ctx, DeliverCommand{"delivery", "task-1"})
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
	reconnect := newService(j, a, map[task.Provider]client.Provider{task.Codex: f}, d)
	r, err = reconnect.Deliver(ctx, DeliverCommand{"delivery", "task-1"})
	if err != nil || r.Receipt.State != task.Uncertain || d.calls != 1 {
		t.Fatal(r, err, d.calls)
	}
	_, err = reconnect.Deliver(ctx, DeliverCommand{"other-delivery", "task-1"})
	if !errors.Is(err, task.ErrUnknown) || d.calls != 1 || d.parent != (task.Parent{ThreadID: "parent", TurnID: "parent-turn"}) {
		t.Fatal(err, d)
	}
}
func TestDeliveryAcknowledgementReplaysWithoutSending(t *testing.T) {
	s, _, _, _, d := setup(task.Claude)
	create(t, s, task.Claude)
	complete(t, s)
	for n := 0; n < 2; n++ {
		r, err := s.Deliver(ctx, DeliverCommand{"delivery", "task-1"})
		if err != nil || r.Receipt.State != task.Known {
			t.Fatal(r, err)
		}
	}
	if d.calls != 1 {
		t.Fatal(d.calls)
	}
}
func TestProgressSurvivesLostProviderAck(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	f.progress = []task.Reference{{ThreadID: "thread"}, reference(task.Codex, "turn-1")}
	f.dispatchErr = errors.New("lost terminal acknowledgement")
	r, err := s.Create(ctx, request(task.Codex))
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
	if j.lineage["create-1"] != reference(task.Codex, "turn-1") {
		t.Fatal(j.lineage)
	}
	createReq := request(task.Codex)
	_, _ = s.Create(ctx, createReq)
	if f.calls != 1 {
		t.Fatal(f.calls)
	}
}

func TestDisclosureRechecksAfterEffect(t *testing.T) {
	s, j, a, f, _ := setup(task.Codex)
	a.denyAt = 4
	r, err := s.Create(ctx, request(task.Codex))
	if err != nil || r == nil || r.Receipt != (task.Receipt{State: task.Uncertain}) || f.calls != 1 {
		t.Fatal(r, err, f.calls)
	}
	op, _ := j.Lookup(ctx, "create-1")
	if !op.Settled || op.Receipt.State != task.Known {
		t.Fatal("lost durable receipt after disclosure refusal")
	}
}

// Nothing happened on a provider refusal, so a caller that lost authority
// afterwards is still refused rather than told the outcome is unknown.
func TestProviderRefusalStaysRefusedAfterLateWithdrawal(t *testing.T) {
	for _, withdrawn := range []string{"parent", "binding"} {
		t.Run(withdrawn, func(t *testing.T) {
			f := parentWindowSetup(t, task.Codex, task.Create)
			f.provider.receipt = task.Receipt{State: task.Rejected, Code: "CONTROLLED_REFUSAL"}
			f.journal.afterFinish = func() {
				if withdrawn == "parent" {
					f.authority.withdrawn = true
				} else {
					f.authority.denied = true
				}
			}
			if out, err := f.mutate(); !errors.Is(err, task.ErrState) || out != nil {
				t.Fatal("refusal became another outcome", out, err)
			}
			requireAbsent(t, f.route, true)
		})
	}
}
func TestFailedProgressCannotBeIgnoredByProvider(t *testing.T) {
	s, _, _, f, _ := setup(task.Codex)
	f.progress = []task.Reference{{ThreadID: "foreign"}, reference(task.Codex, "turn-1")}
	f.ignoreProgressError = true
	r, err := s.Create(ctx, request(task.Codex))
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
}
func TestDeliveredResultCannotBeSentWithAnotherKey(t *testing.T) {
	s, _, _, _, d := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	_, err := s.Deliver(ctx, DeliverCommand{"delivery", "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Deliver(ctx, DeliverCommand{"different-delivery", "task-1"})
	if !errors.Is(err, task.ErrState) || d.calls != 1 {
		t.Fatal(err, d.calls)
	}
}
func TestTerminalEvidenceSurvivesLaterFollowUp(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	_, err := s.Control(ctx, ControlCommand{"follow-up", "task-1", "next", task.Continue})
	if err != nil {
		t.Fatal(err)
	}
	op, _ := j.Lookup(ctx, "create-1")
	if op.Receipt.Result != "final" || op.Receipt.Reference != reference(task.Codex, "turn-1") {
		t.Fatal(op)
	}
}

func TestConcurrentCreatesDispatchOnceThroughService(t *testing.T) {
	s, _, _, f, _ := setup(task.Codex)
	var wg sync.WaitGroup
	for n := 0; n < 24; n++ {
		wg.Go(func() {
			r, err := s.Create(ctx, request(task.Codex))
			if err != nil {
				t.Error(err)
			} else if r.Receipt.State != task.Known && r.Receipt.State != task.Uncertain {
				t.Error(r)
			}
		})
	}
	wg.Wait()
	if f.calls != 1 {
		t.Fatal(f.calls)
	}
}
func TestClaudeNeverInventsProviderTurnIdentity(t *testing.T) {
	s, _, _, f, _ := setup(task.Claude)
	f.receipt.Reference = task.Reference{SessionID: "session", TurnID: "invented-turn"}
	r, err := s.Create(ctx, request(task.Claude))
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
}

func (a *fakeAuthority) RecheckParent(_ context.Context, p task.Parent) error {
	if a.parentDenied || p != (task.Parent{ThreadID: "parent", TurnID: "parent-turn"}) {
		return task.ErrState
	}
	return nil
}
func TestUntrustedParentCannotReceiveTaskResult(t *testing.T) {
	s, _, a, f, d := setup(task.Codex)
	req := request(task.Codex)
	req.Parent.ThreadID = "unrelated-root"
	_, err := s.Create(ctx, req)
	if err == nil || f.calls != 0 {
		t.Fatal(err, f.calls)
	}
	create(t, s, task.Codex)
	complete(t, s)
	a.parentDenied = true
	_, err = s.Deliver(ctx, DeliverCommand{"delivery", "task-1"})
	if err == nil || d.calls != 0 {
		t.Fatal(err, d.calls)
	}
}

func TestReconnectQueriesOperationWithoutSubmittingMutation(t *testing.T) {
	for _, window := range []string{"admit", "dispatch", "finish"} {
		t.Run(window, func(t *testing.T) {
			s, j, a, f, _ := setup(task.Codex)
			switch window {
			case "admit":
				j.failAdmit = true
			case "dispatch":
				f.dispatchErr = errors.New("lost ACK")
			case "finish":
				j.failFinish = true
			}
			_, _ = s.Create(ctx, request(task.Codex))
			calls := f.calls
			reconnect := newService(j, a, nil, nil)
			r, err := reconnect.Operation(ctx, OperationQuery{"create-1"})
			if err != nil || r.Action != task.Create || f.calls != calls {
				t.Fatal(r, err, f.calls)
			}
			want := task.Uncertain
			if window == "finish" {
				want = task.Known
			}
			if r.Receipt.State != want {
				t.Fatal(r)
			}
		})
	}
}
func TestCancelledCallerCannotDispatchNewEffect(t *testing.T) {
	s, _, _, f, _ := setup(task.Codex)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err := s.Create(cancelled, request(task.Codex))
	if !errors.Is(err, context.Canceled) || f.calls != 0 {
		t.Fatal(err, f.calls)
	}
}
func TestCancelReceiptCannotPretendTerminalProof(t *testing.T) {
	s, _, _, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	f.receipt.CancelRequested = true
	f.receipt.Lifecycle = task.Interrupted
	r, err := s.Control(ctx, ControlCommand{"cancel", "task-1", "", task.Cancel})
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
}

func TestClaudeCancelNeedsExplicitCapabilityAndSameInvocation(t *testing.T) {
	s, _, _, f, _ := setup(task.Claude)
	create(t, s, task.Claude)
	f.caps.Cancel = true
	f.receipt.CancelRequested = true
	r, err := s.Control(ctx, ControlCommand{"cancel", "task-1", "", task.Cancel})
	if err != nil || r.Receipt.State != task.Known || r.Receipt.Reference.InvocationID != "create-1" {
		t.Fatal(r, err)
	}
}

func TestRejectionAfterLineageCannotReleaseFence(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	f.progress = []task.Reference{{ThreadID: "thread"}}
	f.receipt = task.Receipt{State: task.Rejected, Code: "TASK_PROVIDER_REFUSED"}
	r, err := s.Create(ctx, request(task.Codex))
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatalf("contradictory receipt: %+v %v", r, err)
	}
	snapshot, _ := j.Read(ctx, "task-1")
	if snapshot.Pending != "create-1" || j.lineage["create-1"].ThreadID != "thread" {
		t.Fatal("lost uncertain lineage", snapshot)
	}
	query, err := s.Operation(ctx, OperationQuery{"create-1"})
	if err != nil || query.Lineage.ThreadID != "thread" || query.Receipt.State != task.Uncertain {
		t.Fatal("lost query lineage", query, err)
	}
	_, _ = s.Create(ctx, request(task.Codex))
	if f.calls != 1 {
		t.Fatal("replayed uncertain effect")
	}
}

func newService(j repo.Journal, a peer.Authority, providers map[task.Provider]client.Provider, d peer.Delivery) *Service {
	s, err := New(j, a, providers, d, intent.Fingerprint, providerclient.NewProgress)
	if err != nil {
		panic(err)
	}
	return s
}

func TestConcurrentProviderCallbacksUseOwningInfraGate(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	f.dispatch = func(progress func(task.Reference) error) {
		var jobs sync.WaitGroup
		for range 32 {
			jobs.Go(func() {
				if err := progress(reference(task.Codex, "turn-1")); err != nil {
					t.Errorf("progress: %v", err)
				}
			})
		}
		jobs.Wait()
	}
	create(t, s, task.Codex)
	op, _ := j.Lookup(ctx, "create-1")
	if !op.Settled || op.Lineage != reference(task.Codex, "turn-1") {
		t.Fatalf("lineage: %+v", op)
	}
}

func TestProgressPublicationLossCannotBeSettledByProviderReceipt(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	j.failProgress = true
	f.progress = []task.Reference{reference(task.Codex, "turn-1")}
	f.ignoreProgressError = true
	out, err := s.Create(ctx, request(task.Codex))
	if err != nil || out.Receipt.State != task.Uncertain {
		t.Fatalf("create: %+v %v", out, err)
	}
	op, _ := j.Lookup(ctx, "create-1")
	snapshot, _ := j.Read(ctx, "task-1")
	if op.Settled || op.Lineage != reference(task.Codex, "turn-1") || snapshot.Pending != "create-1" {
		t.Fatalf("lost progress fence: %+v %+v", op, snapshot)
	}
	replay, err := s.Create(ctx, request(task.Codex))
	if err != nil || replay.Receipt.State != task.Uncertain || f.calls != 1 {
		t.Fatalf("replay: %+v %v calls=%d", replay, err, f.calls)
	}
}

func TestCompletedDispatchRejectsLateProgress(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	var late func(task.Reference) error
	f.dispatch = func(progress func(task.Reference) error) { late = progress }
	create(t, s, task.Codex)
	if err := late(task.Reference{ThreadID: "foreign"}); !errors.Is(err, task.ErrUnknown) {
		t.Fatalf("late callback: %v", err)
	}
	op, _ := j.Lookup(ctx, "create-1")
	if !op.Settled || op.Lineage != (task.Reference{}) {
		t.Fatalf("late progress mutated journal: %+v", op)
	}
}

func TestConstructorRequiresProgressAndFingerprintOwners(t *testing.T) {
	_, j, a, _, _ := setup(task.Codex)
	for _, deps := range []struct {
		hash     client.Fingerprint
		progress client.ProgressFactory
	}{
		{nil, providerclient.NewProgress}, {intent.Fingerprint, nil},
	} {
		s, err := New(j, a, nil, nil, deps.hash, deps.progress)
		if s != nil || !errors.Is(err, task.ErrUnavailable) {
			t.Fatalf("constructor: %+v %v", s, err)
		}
	}
}

func (*fakeJournal) Fenced() bool     { return false }
func (*fakeJournal) Unreadable() bool { return false }
func (j *fakeJournal) Invalidate(_ context.Context, before repo.Snapshot) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	current, ok := j.tasks[before.Task.ID]
	if !ok || current.Revision != before.Revision || current.Task.Admission.Binding != before.Task.Admission.Binding {
		return task.ErrConflict
	}
	current.Task.Admission.State = task.AdmissionRevoked
	current.Revision++
	j.tasks[before.Task.ID] = current
	if j.failFinish {
		return errors.New("lost revoke acknowledgement")
	}
	return nil
}

// Exact-parent tests exercise the existing atomic journal CAS, not a provider
// permission, filesystem durability or a native installed capability.
type exactParentCountingProvider struct {
	*fakeProvider
	supports int
}

func (p *exactParentCountingProvider) Supports(c context.Context, b task.Binding) (task.Capabilities, error) {
	p.supports++
	return p.fakeProvider.Supports(c, b)
}

func TestContinueExactRejectsDifferentParentBeforeAnyProviderWork(t *testing.T) {
	for _, parent := range []string{"", "bad\x00parent", "foreign-dispatch", "stale-dispatch"} {
		t.Run(parent, func(t *testing.T) {
			_, j, a, f, d := setup(task.Codex)
			p := &exactParentCountingProvider{fakeProvider: f}
			s := newService(j, a, map[task.Provider]client.Provider{task.Codex: p}, d)
			create(t, s, task.Codex)
			complete(t, s)
			before, _ := j.Read(ctx, "task-1")
			supports := p.supports
			_, err := s.ContinueExact(ctx, ContinueExactCommand{"next", "task-1", "next", parent})
			want := task.ErrIdentity
			if !task.ID(parent) {
				want = task.ErrInvalid
			}
			if !errors.Is(err, want) {
				t.Fatal(err, want)
			}
			after, _ := j.Read(ctx, "task-1")
			op, _ := j.Lookup(ctx, "next")
			if *after != *before || op != nil || p.supports != supports || f.calls != 1 || f.reads != 1 {
				t.Fatal("rejected parent changed task, journal or provider")
			}
		})
	}
}

func TestContinueExactBindsRequestedParentInReplay(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	req := ContinueExactCommand{"follow-up", "task-1", "next", "create-1"}
	out, err := s.ContinueExact(ctx, req)
	if err != nil || out.Receipt.State != task.Known || out.Receipt.Reference != reference(task.Codex, "turn-2") {
		t.Fatal(out, err)
	}
	op, _ := j.Lookup(ctx, req.OperationID)
	if op.Intent.Expected != reference(task.Codex, "turn-1") || op.Intent.Binding != binding(task.Codex) || op.Intent.OperationID == req.ExpectedDispatchID {
		t.Fatal("requested parent/provider identity was substituted", op)
	}
	clean := op.Intent
	clean.Digest = ""
	if op.Intent.Digest == s.digest(clean, req.Message) {
		t.Fatal("exact guard absent from durable fingerprint")
	}
	if replay, err := s.ContinueExact(ctx, req); err != nil || *replay != *out {
		t.Fatal(replay, err)
	}
	changed := req
	changed.ExpectedDispatchID = "follow-up"
	if _, err := s.ContinueExact(ctx, changed); !errors.Is(err, task.ErrConflict) {
		t.Fatal(err)
	}
	if _, err := s.Control(ctx, ControlCommand{req.OperationID, req.TaskID, req.Message, task.Continue}); !errors.Is(err, task.ErrConflict) {
		t.Fatal("unguarded replay bypassed guard", err)
	}
	if f.calls != 2 {
		t.Fatal("replay dispatched", f.calls)
	}
}

type exactParentBarrierProvider struct {
	*fakeProvider
	entered, release chan struct{}
}

func (p *exactParentBarrierProvider) Supports(c context.Context, b task.Binding) (task.Capabilities, error) {
	close(p.entered)
	<-p.release
	return p.fakeProvider.Supports(c, b)
}

func TestContinueExactSnapshotCASPreventsParentSubstitution(t *testing.T) {
	winner, j, a, f, d := setup(task.Codex)
	create(t, winner, task.Codex)
	complete(t, winner)
	blocked := &exactParentBarrierProvider{fakeProvider: &fakeProvider{caps: f.caps, receipt: task.Receipt{State: task.Known, Reference: reference(task.Codex, "turn-3"), Lifecycle: task.Running}}, entered: make(chan struct{}), release: make(chan struct{})}
	loser := newService(j, a, map[task.Provider]client.Provider{task.Codex: blocked}, d)
	done := make(chan error, 1)
	go func() {
		_, err := loser.ContinueExact(ctx, ContinueExactCommand{"loser", "task-1", "next", "create-1"})
		done <- err
	}()
	await(t, blocked.entered)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	if _, err := winner.ContinueExact(ctx, ContinueExactCommand{"winner", "task-1", "winner", "create-1"}); err != nil {
		t.Fatal(err)
	}
	f.observation.Reference = f.receipt.Reference
	complete(t, winner)
	before, _ := j.Read(ctx, "task-1")
	close(blocked.release)
	if err := awaitError(t, done); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("changed snapshot accepted", err)
	}
	after, _ := j.Read(ctx, "task-1")
	op, _ := j.Lookup(ctx, "loser")
	if blocked.calls != 0 || f.calls != 2 || op != nil || *after != *before || after.Task.DispatchID != "winner" {
		t.Fatal("CAS substituted the later completed parent or sent an effect")
	}
}

func TestContinueExactLostAcknowledgementsNeverReplayEffects(t *testing.T) {
	for _, window := range []string{"admit", "provider", "progress", "finish", "rejected"} {
		t.Run(window, func(t *testing.T) {
			s, j, _, f, _ := setup(task.Codex)
			create(t, s, task.Codex)
			complete(t, s)
			f.receipt.Reference = reference(task.Codex, "turn-2")
			switch window {
			case "admit":
				j.failAdmit = true
			case "provider":
				f.progress = []task.Reference{f.receipt.Reference}
				f.dispatchErr = errors.New("lost provider acknowledgement")
			case "progress":
				f.progress = []task.Reference{f.receipt.Reference}
				j.failProgress = true
			case "finish":
				j.failFinish = true
			case "rejected":
				f.receipt = task.Receipt{State: task.Rejected, Code: "PROVIDER_REFUSED"}
			}
			req := ContinueExactCommand{"follow-up", "task-1", "next", "create-1"}
			first, err := s.ContinueExact(ctx, req)
			if window == "admit" {
				if !errors.Is(err, task.ErrUnknown) {
					t.Fatal(first, err)
				}
			} else if err != nil || first.Receipt.State != task.Uncertain && window != "rejected" || window == "rejected" && first.Receipt.State != task.Rejected {
				t.Fatal(first, err)
			}
			calls := f.calls
			replay, err := s.ContinueExact(ctx, req)
			if err != nil {
				t.Fatal(replay, err)
			}
			// A lost Finish ACK is known only because this fixture actually retained
			// a settled receipt. Other uncertain windows remain pending/unknown.
			want := task.Uncertain
			if window == "finish" {
				want = task.Known
			}
			if window == "rejected" {
				want = task.Rejected
			}
			if replay.Receipt.State != want || f.calls != calls {
				t.Fatal(replay, f.calls, calls)
			}
			changed := req
			changed.ExpectedDispatchID = "foreign"
			if _, err := s.ContinueExact(ctx, changed); !errors.Is(err, task.ErrConflict) {
				t.Fatal(err)
			}
			if _, err := s.Control(ctx, ControlCommand{req.OperationID, req.TaskID, req.Message, task.Continue}); !errors.Is(err, task.ErrConflict) {
				t.Fatal(err)
			}
			if f.calls != calls {
				t.Fatal("uncertain/rejected operation replayed")
			}
		})
	}
}

func TestContinueExactConcurrentSameOperationHasOneEffect(t *testing.T) {
	s, _, _, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	req := ContinueExactCommand{"follow-up", "task-1", "next", "create-1"}
	start := make(chan struct{})
	done := make(chan error, 2)
	for n := 0; n < 2; n++ {
		go func() { <-start; _, err := s.ContinueExact(ctx, req); done <- err }()
	}
	close(start)
	for n := 0; n < 2; n++ {
		if err := awaitError(t, done); err != nil && !errors.Is(err, task.ErrUnknown) && !errors.Is(err, task.ErrIdentity) {
			t.Fatal(err)
		}
	}
	if f.calls != 2 {
		t.Fatal("concurrent replay sent duplicate effect", f.calls)
	}
}

func TestLegacyContinueDigestAndPositionalCallersRemainCompatible(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	req := ControlCommand{"follow-up", "task-1", "next", task.Continue}
	if _, err := s.Control(ctx, req); err != nil {
		t.Fatal(err)
	}
	op, _ := j.Lookup(ctx, req.OperationID)
	oldIntent := op.Intent
	oldIntent.Digest = ""
	bytes, err := json.Marshal(struct {
		Intent  task.Intent
		Message string
	}{oldIntent, req.Message})
	if err != nil || intent.Fingerprint(bytes) != op.Intent.Digest {
		t.Fatal("legacy canonical digest changed", err)
	}
	if _, err := s.Control(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ContinueExact(ctx, ContinueExactCommand{req.OperationID, req.TaskID, req.Message, "create-1"}); !errors.Is(err, task.ErrConflict) {
		t.Fatal("legacy operation upgraded implicitly", err)
	}
	if f.calls != 2 {
		t.Fatal(f.calls)
	}
}

func TestResumeExactRejectsHistoricalParentBeforeProviderWork(t *testing.T) {
	_, j, a, f, d := setup(task.Claude)
	p := &exactParentCountingProvider{fakeProvider: f}
	s := newService(j, a, map[task.Provider]client.Provider{task.Claude: p}, d)
	create(t, s, task.Claude)
	complete(t, s)
	f.receipt.Reference = reference(task.Claude, "turn-2")
	if _, err := s.ResumeExact(ctx, ResumeExactCommand{"follow-up", "task-1", "next", "create-1"}); err != nil {
		t.Fatal(err)
	}
	f.observation.Reference = f.receipt.Reference
	complete(t, s)
	for _, parent := range []string{"", "bad\x00parent", "create-1", "foreign"} {
		t.Run(parent, func(t *testing.T) {
			before, _ := j.Read(ctx, "task-1")
			supports, calls, reads := p.supports, f.calls, f.reads
			_, err := s.ResumeExact(ctx, ResumeExactCommand{"third", "task-1", "next", parent})
			want := task.ErrIdentity
			if !task.ID(parent) {
				want = task.ErrInvalid
			}
			if !errors.Is(err, want) {
				t.Fatal(err, want)
			}
			after, _ := j.Read(ctx, "task-1")
			op, _ := j.Lookup(ctx, "third")
			if *after != *before || op != nil || p.supports != supports || f.calls != calls || f.reads != reads {
				t.Fatal("historical parent substituted latest or performed provider work")
			}
		})
	}
}

func TestResumeExactReplayBindsPayloadParentAndAction(t *testing.T) {
	s, j, _, f, _ := setup(task.Claude)
	create(t, s, task.Claude)
	complete(t, s)
	f.receipt.Reference = reference(task.Claude, "turn-2")
	req := ResumeExactCommand{"follow-up", "task-1", "next", "create-1"}
	out, err := s.ResumeExact(ctx, req)
	if err != nil || out.Receipt.State != task.Known || out.Receipt.Reference != reference(task.Claude, "turn-2") {
		t.Fatal(out, err)
	}
	op, _ := j.Lookup(ctx, req.OperationID)
	clean := op.Intent
	clean.Digest = ""
	if op.Intent.Action != task.Resume || op.Intent.Expected != reference(task.Claude, "turn-1") || op.Intent.Binding != binding(task.Claude) || op.Intent.Digest == s.digest(clean, req.Message) {
		t.Fatal("guard/action/binding absent from admitted intent", op)
	}
	if replay, err := s.ResumeExact(ctx, req); err != nil || *replay != *out {
		t.Fatal(replay, err)
	}
	for _, mutate := range []func(*ResumeExactCommand){
		func(r *ResumeExactCommand) { r.ExpectedDispatchID = "follow-up" },
		func(r *ResumeExactCommand) { r.Message = "changed payload" },
		func(r *ResumeExactCommand) { r.TaskID = "other-task" },
	} {
		changed := req
		mutate(&changed)
		if _, err := s.ResumeExact(ctx, changed); !errors.Is(err, task.ErrConflict) {
			t.Fatal("changed exact replay accepted", err)
		}
	}
	if _, err := s.Control(ctx, ControlCommand{req.OperationID, req.TaskID, req.Message, task.Resume}); !errors.Is(err, task.ErrConflict) {
		t.Fatal("unguarded replay bypassed parent", err)
	}
	if _, err := s.ContinueExact(ctx, ContinueExactCommand{req.OperationID, req.TaskID, req.Message, req.ExpectedDispatchID}); !errors.Is(err, task.ErrConflict) {
		t.Fatal("ResumeExact aliased ContinueExact", err)
	}
	if f.calls != 2 {
		t.Fatal("replay dispatched", f.calls)
	}
}

func TestResumeExactSnapshotCASPreventsParentSubstitution(t *testing.T) {
	winner, j, a, f, d := setup(task.Claude)
	create(t, winner, task.Claude)
	complete(t, winner)
	blocked := &exactParentBarrierProvider{fakeProvider: &fakeProvider{caps: f.caps, receipt: task.Receipt{State: task.Known, Reference: task.Reference{SessionID: "session", InvocationID: "loser"}, Lifecycle: task.Running}}, entered: make(chan struct{}), release: make(chan struct{})}
	loser := newService(j, a, map[task.Provider]client.Provider{task.Claude: blocked}, d)
	done := make(chan error, 1)
	go func() {
		_, err := loser.ResumeExact(ctx, ResumeExactCommand{"loser", "task-1", "next", "create-1"})
		done <- err
	}()
	await(t, blocked.entered)
	f.receipt.Reference = reference(task.Claude, "turn-2")
	if _, err := winner.ResumeExact(ctx, ResumeExactCommand{"follow-up", "task-1", "winner", "create-1"}); err != nil {
		t.Fatal(err)
	}
	f.observation.Reference = f.receipt.Reference
	complete(t, winner)
	before, _ := j.Read(ctx, "task-1")
	close(blocked.release)
	if err := awaitError(t, done); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("changed snapshot admitted stale session parent", err)
	}
	after, _ := j.Read(ctx, "task-1")
	op, _ := j.Lookup(ctx, "loser")
	if blocked.calls != 0 || f.calls != 2 || op != nil || *after != *before || after.Task.DispatchID != "follow-up" {
		t.Fatal("resume CAS substituted newer parent or sent effect")
	}
}

func TestResumeExactRejectsCrossedClaudeSessionOrInvocation(t *testing.T) {
	for _, ref := range []task.Reference{
		{SessionID: "other-session", InvocationID: "follow-up"},
		{SessionID: "session", InvocationID: "create-1"},
		{SessionID: "session", InvocationID: "crossed-invocation"},
	} {
		t.Run(ref.SessionID+"/"+ref.InvocationID, func(t *testing.T) {
			s, j, _, f, _ := setup(task.Claude)
			create(t, s, task.Claude)
			complete(t, s)
			before, _ := j.Lookup(ctx, "create-1")
			f.receipt.Reference = ref
			f.progress = []task.Reference{ref}
			req := ResumeExactCommand{"follow-up", "task-1", "next", "create-1"}
			out, err := s.ResumeExact(ctx, req)
			if err != nil || out.Receipt.State != task.Uncertain {
				t.Fatal("crossed lineage settled", out, err)
			}
			if replay, err := s.ResumeExact(ctx, req); err != nil || replay.Receipt.State != task.Uncertain || f.calls != 2 {
				t.Fatal("crossed lineage replayed", replay, err)
			}
			op, _ := j.Lookup(ctx, "follow-up")
			old, _ := j.Lookup(ctx, "create-1")
			if op.Settled || op.Lineage != (task.Reference{}) || old.Receipt != before.Receipt {
				t.Fatal("crossed session rewrote lineage or old result", op, old)
			}
		})
	}
}

type parentWindowAuthority struct {
	*fakeAuthority
	parent       task.Parent
	withdrawn    bool
	parentChecks int
}

func (a *parentWindowAuthority) RecheckParent(_ context.Context, parent task.Parent) error {
	a.parentChecks++
	if a.withdrawn || parent != a.parent {
		return task.ErrState
	}
	return nil
}

type parentWindowProvider struct {
	*fakeProvider
	afterSupports func()
	supports      int
}

func (p *parentWindowProvider) Supports(ctx context.Context, b task.Binding) (task.Capabilities, error) {
	p.supports++
	caps, err := p.fakeProvider.Supports(ctx, b)
	if p.afterSupports != nil {
		p.afterSupports()
	}
	return caps, err
}

type parentWindowJournal struct {
	*fakeJournal
	afterAdmit, afterFinish func()
	admits                  int
}

func (j *parentWindowJournal) Admit(ctx context.Context, i task.Intent, revision uint64, prepared task.Task) (*repo.Admission, error) {
	j.admits++
	out, err := j.fakeJournal.Admit(ctx, i, revision, prepared)
	if j.afterAdmit != nil {
		j.afterAdmit()
	}
	return out, err
}
func (j *parentWindowJournal) Finish(ctx context.Context, id string, r task.Receipt, next task.Task) error {
	err := j.fakeJournal.Finish(ctx, id, r, next)
	if j.afterFinish != nil {
		j.afterFinish()
	}
	return err
}

type parentWindowFixture struct {
	service   *Service
	journal   *parentWindowJournal
	authority *parentWindowAuthority
	provider  *parentWindowProvider
	route     *taskrepo.Route
	kind      task.Provider
	action    task.Action
}

func parentWindowSetup(t *testing.T, kind task.Provider, action task.Action) *parentWindowFixture {
	t.Helper()
	_, _, baseAuthority, baseProvider, delivery := setup(kind)
	f := &parentWindowFixture{journal: &parentWindowJournal{fakeJournal: journal()},
		authority: &parentWindowAuthority{fakeAuthority: baseAuthority, parent: request(kind).Parent},
		provider:  &parentWindowProvider{fakeProvider: baseProvider}, kind: kind, action: action}
	owner, route := ownerRoute(t, f.journal)
	f.route = route
	selectService := func() {
		var err error
		f.service, err = NewOwned(f.route, f.authority, map[task.Provider]client.Provider{kind: f.provider}, delivery, intent.Fingerprint, providerclient.NewProgress)
		if err != nil {
			t.Fatal(err)
		}
	}
	selectService()
	if action != task.Create {
		create(t, f.service, kind)
		complete(t, f.service)
		var err error
		f.route, err = owner.Select(selection(2, "fresh-coding-turn"))
		if err != nil {
			t.Fatal(err)
		}
		selectService()
		f.provider.receipt.Reference = reference(kind, "turn-2")
	}
	return f
}
func (f *parentWindowFixture) operationID() string {
	if f.action == task.Create {
		return "create-1"
	}
	return "follow-up"
}
func (f *parentWindowFixture) mutate() (*ControlResult, error) {
	if f.action == task.Create {
		out, err := f.service.Create(ctx, request(f.kind))
		if out == nil {
			return nil, err
		}
		return &ControlResult{out.OperationID, out.TaskID, out.Receipt}, err
	}
	if f.action == task.Continue {
		out, err := f.service.ContinueExact(ctx, ContinueExactCommand{"follow-up", "task-1", "next", "create-1"})
		if out == nil {
			return nil, err
		}
		return &ControlResult{out.OperationID, out.TaskID, out.Receipt}, err
	}
	out, err := f.service.ResumeExact(ctx, ResumeExactCommand{"follow-up", "task-1", "next", "create-1"})
	if out == nil {
		return nil, err
	}
	return &ControlResult{out.OperationID, out.TaskID, out.Receipt}, err
}
func parentWindowCases() []struct {
	name   string
	kind   task.Provider
	action task.Action
} {
	return []struct {
		name   string
		kind   task.Provider
		action task.Action
	}{
		{"codex create", task.Codex, task.Create}, {"claude create", task.Claude, task.Create},
		{"codex continue", task.Codex, task.Continue}, {"claude resume", task.Claude, task.Resume},
	}
}
func TestParentWithdrawalBeforeDispatch(t *testing.T) {
	for _, c := range parentWindowCases() {
		t.Run(c.name, func(t *testing.T) {
			for _, window := range []string{"before-supports", "supports", "admit", "before-send"} {
				t.Run(window, func(t *testing.T) {
					f := parentWindowSetup(t, c.kind, c.action)
					sends, admits, supports := f.provider.calls, f.journal.admits, f.provider.supports
					withdraw := func() { f.authority.withdrawn = true }
					switch window {
					case "before-supports":
						withdraw()
					case "supports":
						f.provider.afterSupports = withdraw
					case "admit":
						f.journal.afterAdmit = withdraw
					case "before-send":
						f.service.progress = func(record func(context.Context, task.Reference) error) client.Progress {
							withdraw()
							return providerclient.NewProgress(record)
						}
					}
					out, err := f.mutate()
					if f.provider.calls != sends {
						t.Fatalf("parent withdrawn during %s reached Dispatch: sends=%d before=%d", window, f.provider.calls, sends)
					}
					if window == "before-supports" || window == "supports" {
						if !errors.Is(err, task.ErrState) || out != nil || f.journal.admits != admits {
							t.Fatalf("pre-admission withdrawal: out=%+v err=%v admits=%d", out, err, f.journal.admits)
						}
						if window == "before-supports" && f.provider.supports != supports {
							t.Fatal("withdrawn parent reached Supports")
						}
					} else {
						if err != nil || out == nil || out.Receipt.State != task.Uncertain || f.journal.admits != admits+1 {
							t.Fatalf("post-admission withdrawal: out=%+v err=%v admits=%d", out, err, f.journal.admits)
						}
						op, _ := f.journal.Lookup(ctx, f.operationID())
						if op == nil || op.Settled || op.Intent.Parent != f.authority.parent {
							t.Fatal("withdrawal settled or changed the original intent")
						}
						requireAbsent(t, f.route, true)
						beforeSends, beforeAdmits := f.provider.calls, f.journal.admits
						_, _ = f.mutate()
						opRead, err := f.service.Operation(ctx, OperationQuery{f.operationID()})
						if err != nil || opRead.Receipt.State != task.Uncertain || f.provider.calls != beforeSends || f.journal.admits != beforeAdmits {
							t.Fatal("retained unknown became another admission/send", err)
						}
					}
				})
			}
		})
	}
}
func TestParentWithdrawalAfterEffectWithholdsTheReceiptAsUnknown(t *testing.T) {
	for _, c := range parentWindowCases() {
		t.Run(c.name, func(t *testing.T) {
			for _, window := range []string{"dispatch", "finish"} {
				t.Run(window, func(t *testing.T) {
					f := parentWindowSetup(t, c.kind, c.action)
					sends := f.provider.calls
					f.provider.receipt.Lifecycle, f.provider.receipt.Result = task.Completed, "known child result"
					withdraw := func() { f.authority.withdrawn = true }
					if window == "dispatch" {
						f.provider.dispatch = func(func(task.Reference) error) { withdraw() }
					} else {
						f.journal.afterFinish = withdraw
					}
					out, err := f.mutate()
					if err != nil || out == nil || out.Receipt != (task.Receipt{State: task.Uncertain}) || f.provider.calls != sends+1 {
						t.Fatalf("completed effect refused or disclosed: out=%+v err=%v sends=%d", out, err, f.provider.calls)
					}
					requireAbsent(t, f.route, true)
					op, err := f.service.Operation(ctx, OperationQuery{f.operationID()})
					if err != nil || op.Receipt.State != task.Known || op.Receipt.Result != "known child result" {
						t.Fatal("discarded known durable receipt", op, err)
					}
					reads := f.provider.reads
					result, err := f.service.Result(ctx, ResultQuery{"task-1"})
					if err != nil || !result.Retained || result.Text != "known child result" || f.provider.reads != reads {
						t.Fatal("historical read depends on a live parent or polls again", result, err)
					}
					_, err = f.service.Deliver(ctx, DeliverCommand{"delivery-blocked", "task-1"})
					if !errors.Is(err, task.ErrState) {
						t.Fatal("withdrawn parent delivery was allowed", err)
					}
					_, _ = f.mutate()
					if f.provider.calls != sends+1 {
						t.Fatal("disclosure refusal became retry")
					}
				})
			}
		})
	}
}
func TestParentlessTaskDispatchDoesNotInventParentAuthority(t *testing.T) {
	f := parentWindowSetup(t, task.Codex, task.Create)
	req := request(task.Codex)
	req.Parent = task.Parent{}
	f.authority.withdrawn = true
	out, err := f.service.Create(ctx, req)
	if err != nil || out.Receipt.State != task.Known || f.authority.parentChecks != 0 || f.provider.calls != 1 {
		t.Fatal(out, err, f.authority.parentChecks, f.provider.calls)
	}
}

// Every retained operation is matched by the digest of these exact bytes.
func TestOperationDigestInputBytes(t *testing.T) {
	var input []byte
	service := &Service{fingerprint: func(raw []byte) string {
		input = append([]byte(nil), raw...)
		return intent.Fingerprint(raw)
	}}
	const message = "run <a> & \u2028 проверка"
	plain := task.Intent{OperationID: "operation", TaskID: "task", Action: task.Create, Binding: binding(task.Codex)}
	full := plain
	full.Action = task.Cancel
	full.Admission = task.AdmissionBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 9007199254740993, ParticipantID: "participant", TurnID: "farol-turn"}
	full.Parent = task.Parent{ThreadID: "parent", TurnID: "parent-turn"}
	full.Expected = task.Reference{ThreadID: "thread", TurnID: "turn"}
	full.ExactDispatchID = "dispatch"
	for _, tc := range []struct {
		name   string
		digest func() string
		want   string
		sha    string
	}{
		{"DigestPlain", func() string { return service.digestWithDispatch(plain, message, "") }, `{"Intent":{"OperationID":"operation","TaskID":"task","Digest":"","Action":"create","Binding":{"Provider":"codex","ProfileID":"dev","HostID":"host-A","ProjectID":"project","WorkspaceID":"writer","Project":{"Path":"/fixture/project","Device":"1","Inode":"2","GitCommonDirectory":"/fixture/project/.git"},"Writer":{"Path":"/fixture/writer","Device":"1","Inode":"3","GitCommonDirectory":"/fixture/project/.git"},"ModelAlias":"selected","Model":"installed-model","Effort":"high","ConfigDigest":"config-A"},"Parent":{"ThreadID":"","TurnID":""},"Expected":{"SessionID":"","ThreadID":"","TurnID":"","InvocationID":""}},"Message":"run \u003ca\u003e \u0026 \u2028 проверка"}`, "d4564151b1176cb51add15ad18fd7e838892ba8f084ed85e573075d05dc6dd38"},
		{"DigestFull", func() string { return service.digestWithDispatch(full, "", "") }, `{"Intent":{"Admission":{"OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"farol-turn"},"OperationID":"operation","TaskID":"task","Digest":"","Action":"cancel","Binding":{"Provider":"codex","ProfileID":"dev","HostID":"host-A","ProjectID":"project","WorkspaceID":"writer","Project":{"Path":"/fixture/project","Device":"1","Inode":"2","GitCommonDirectory":"/fixture/project/.git"},"Writer":{"Path":"/fixture/writer","Device":"1","Inode":"3","GitCommonDirectory":"/fixture/project/.git"},"ModelAlias":"selected","Model":"installed-model","Effort":"high","ConfigDigest":"config-A"},"Parent":{"ThreadID":"parent","TurnID":"parent-turn"},"Expected":{"SessionID":"","ThreadID":"thread","TurnID":"turn","InvocationID":""},"ExactDispatchID":"dispatch"},"Message":""}`, "9c9c15d1c521ccb1f0c3dca01f4d7dbc7efa8b3324114f925baca8bf11766822"},
		{"DigestDispatch", func() string { return service.digestWithDispatch(full, message, "parent-dispatch") }, `{"Intent":{"Admission":{"OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"farol-turn"},"OperationID":"operation","TaskID":"task","Digest":"","Action":"cancel","Binding":{"Provider":"codex","ProfileID":"dev","HostID":"host-A","ProjectID":"project","WorkspaceID":"writer","Project":{"Path":"/fixture/project","Device":"1","Inode":"2","GitCommonDirectory":"/fixture/project/.git"},"Writer":{"Path":"/fixture/writer","Device":"1","Inode":"3","GitCommonDirectory":"/fixture/project/.git"},"ModelAlias":"selected","Model":"installed-model","Effort":"high","ConfigDigest":"config-A"},"Parent":{"ThreadID":"parent","TurnID":"parent-turn"},"Expected":{"SessionID":"","ThreadID":"thread","TurnID":"turn","InvocationID":""},"ExactDispatchID":"dispatch"},"Message":"run \u003ca\u003e \u0026 \u2028 проверка","ExpectedDispatchID":"parent-dispatch"}`, "0b7a81df6866136c577c1174530b4810c6e9f96435a02ef95fd47f35f12b5aa0"},
	} {
		got := tc.digest()
		if string(input) != tc.want || got != tc.sha {
			t.Errorf("changed bytes: %s %s\nchanged bytes: %sSHA %s", tc.name, input, tc.name, got)
		}
	}
}
