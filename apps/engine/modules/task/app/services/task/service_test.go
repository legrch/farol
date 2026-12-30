package task

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	admissioncontract "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/admission"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

// These providers and atomic in-memory journals prove application policy only.
// They do not qualify durable filesystem publication, a native host or a provider.
// CPU policy fixtures: real Task Service/Owner and atomic memory journal; no
// native persistence, CLI/provider operation or actual parent Chat qualification.

var ctx = context.Background()

type fakeJournal struct {
	repo.AdmissionJournal                            // what no test here reaches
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
func (p *fakeProvider) DispatchObserved(_ context.Context, _ client.Dispatch, progress func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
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

// refusingJournal answers every admission with one error and stores nothing.
type refusingJournal struct {
	*fakeJournal
	err error
}

func (j refusingJournal) Admit(context.Context, task.Intent, uint64, task.Task) (*repo.Admission, error) {
	return nil, j.err
}

// Only a journal without room says that nothing was stored. One that went away
// may hold the operation.
func TestAFullJournalIsUnavailableAndALostOneUnknown(t *testing.T) {
	for _, c := range []struct{ met, want error }{
		{task.ErrFull, task.ErrUnavailable},
		{task.ErrUnavailable, task.ErrUnknown},
		{task.ErrUnknown, task.ErrUnknown},
		{errors.New("lost admit acknowledgement"), task.ErrUnknown},
	} {
		_, j, a, f, _ := setup(task.Codex)
		s := newService(refusingJournal{j, c.met}, a, map[task.Provider]client.Provider{task.Codex: f}, nil)
		if out, err := s.Create(ctx, request(task.Codex)); out != nil || err != c.want || f.calls != 0 {
			t.Fatal(c.met, out, err, f.calls)
		}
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

// A delegation whose turn completed without a text to read keeps waiting: the
// terminal state is not stored.
func TestObserveKeepsADelegationWithoutItsTextRunning(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	f.observation.Lifecycle, f.observation.Result, f.observation.Unreadable = task.Completed, "", true
	if _, err := s.Result(ctx, ResultQuery{"task-1"}); !errors.Is(err, task.ErrUnknown) {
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

// The one refusal that a thread does not contradict.
func TestACreateThatWasNotSentIsRefusedWithItsThread(t *testing.T) {
	refused := task.Receipt{State: task.Rejected, Code: task.NotSent}
	for at, settled := range map[task.Reference]bool{{ThreadID: "thread"}: true, {ThreadID: "thread", TurnID: "turn"}: false} {
		s, j, _, f, _ := setup(task.Codex)
		f.progress, f.receipt = []task.Reference{at}, refused
		r, err := s.Create(ctx, request(task.Codex))
		if err != nil || (r.Receipt == refused) != settled || !settled && r.Receipt.State != task.Uncertain {
			t.Fatal(at, r, err)
		}
		snapshot, _ := j.Read(ctx, "task-1")
		if (snapshot.Pending == "") != settled || (snapshot.Task.Lifecycle == task.Refused) != settled {
			t.Fatal(at, snapshot)
		}
	}
}

// turnJournal serves a turn over a bare journal, which keeps older dispatches
// beside the newest.
type turnJournal struct{ repo.Journal }

func (j turnJournal) LookupRetained(ctx context.Context, id string) (*repo.Operation, error) {
	return j.Lookup(ctx, id)
}

func newService(j repo.Journal, a peer.Authority, providers map[task.Provider]client.Provider, d peer.Delivery) *Service {
	s, err := New(turnJournal{j}, a, providers, d, intent.Fingerprint, providerclient.NewProgress)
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
		s, err := New(turnJournal{j}, a, nil, nil, deps.hash, deps.progress)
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

// sum is the identity that exactly these canonical bytes have.
func sum(canonical []byte) string {
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:])
}

// The existing atomic memory journal is policy evidence only. These tests do
// not prove filesystem durability, host/process lifetime or provider capability.

func selection(epoch uint64, turn string) task.CurrentBinding {
	return task.CurrentBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task-1", TaskEpoch: epoch, ParticipantID: "coding-participant", TurnID: turn}
}
func ownedService(t *testing.T, r *taskrepo.Route, a *fakeAuthority, f *fakeProvider, d *fakeDelivery) *Service {
	t.Helper()
	s, err := NewOwned(r, a, map[task.Provider]client.Provider{a.binding.Provider: f}, d, intent.Fingerprint, providerclient.NewProgress)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func ownerRoute(t *testing.T, j repo.AdmissionJournal) (*taskrepo.Owner, *taskrepo.Route) {
	t.Helper()
	o, err := taskrepo.New(j, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	r, err := o.Select(selection(1, "initiating-turn"))
	if err != nil {
		t.Fatal(err)
	}
	return o, r
}
func current(r repo.CurrentTaskAdmission) (*task.CurrentBinding, error) {
	var out *task.CurrentBinding
	err := r.WithCurrent(ctx, func(b *task.CurrentBinding) error {
		if b != nil {
			copy := *b
			out = &copy
		}
		return nil
	})
	return out, err
}
func requireAbsent(t *testing.T, r repo.CurrentTaskAdmission, unavailable bool) {
	t.Helper()
	b, err := current(r)
	if b != nil || (unavailable && !errors.Is(err, task.ErrUnavailable)) || (!unavailable && err != nil) {
		t.Fatalf("admission=%+v error=%v unavailable=%v", b, err, unavailable)
	}
}
func requireActive(t *testing.T, r *taskrepo.Route) {
	t.Helper()
	b, err := current(r)
	if err != nil || b == nil || *b != r.Selection() {
		t.Fatalf("admission=%+v error=%v", b, err)
	}
}
func await(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(3 * time.Second):
		t.Fatal("test-owned writer did not reach barrier")
	}
}
func awaitError(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("test-owned writer did not return")
		return nil
	}
}

type blockedJournal struct {
	*fakeJournal
	admit, finish, invalidate    bool
	entered, release             chan struct{}
	revokeEntered, revokeRelease chan struct{}
}

func (j *blockedJournal) Admit(c context.Context, i task.Intent, v uint64, next task.Task) (*repo.Admission, error) {
	if j.admit {
		close(j.entered)
		<-j.release
	}
	return j.fakeJournal.Admit(c, i, v, next)
}
func (j *blockedJournal) Finish(c context.Context, id string, receipt task.Receipt, next task.Task) error {
	if j.finish {
		close(j.entered)
		<-j.release
	}
	return j.fakeJournal.Finish(c, id, receipt, next)
}
func (j *blockedJournal) Invalidate(c context.Context, before repo.Snapshot) error {
	if j.invalidate {
		close(j.revokeEntered)
		<-j.revokeRelease
	}
	return j.fakeJournal.Invalidate(c, before)
}

func TestOwnedAdmissionPublishesOnlyAfterSettledIntentAndClosesOnResult(t *testing.T) {
	for _, provider := range []task.Provider{task.Codex, task.Claude} {
		t.Run(string(provider), func(t *testing.T) {
			_, j, a, f, d := setup(provider)
			store := &blockedJournal{fakeJournal: j, admit: true, entered: make(chan struct{}), release: make(chan struct{})}
			_, r := ownerRoute(t, store)
			s := ownedService(t, r, a, f, d)
			requireAbsent(t, r, false)
			// The published contract and service use the same owning route.
			controller, err := admissioncap.New(r, r.Selection())
			if err != nil {
				t.Fatal(err)
			}
			contract := admissioncontract.New(controller)
			f.dispatch = func(func(task.Reference) error) {
				if err := contract.WithCurrent(ctx, func(b *admissioncontract.Binding) error {
					if b == nil || b.TaskID != "task-1" || b.TurnID != "initiating-turn" || b.SessionID != "authority-session" {
						return task.ErrIdentity
					}
					b.TurnID = "mutated-copy"
					return nil
				}); err != nil {
					t.Errorf("published contract: %v", err)
				}
			}
			done := make(chan error, 1)
			go func() { _, err := s.Create(ctx, request(provider)); done <- err }()
			await(t, store.entered)
			// This no-IO inspection must complete while the journal is blocked.
			requireAbsent(t, r, true)
			close(store.release)
			if err := awaitError(t, done); err != nil {
				t.Fatal(err)
			}
			requireActive(t, r)
			before, _ := j.Read(ctx, "task-1")
			if before.Task.Admission.State != task.AdmissionActive || before.Task.Reference.SessionID == before.Task.Admission.Binding.SessionID {
				t.Fatal("admission and provider lineage mixed")
			}
			complete(t, s)
			requireAbsent(t, r, false)
			after, _ := j.Read(ctx, "task-1")
			if after.Task.Admission.State != task.AdmissionClosed || after.Task.DispatchID != "create-1" {
				t.Fatalf("terminal publication: %+v", after)
			}
		})
	}
}

func TestOwnedUnknownWindowsNeverReactivateFromReadOrReplay(t *testing.T) {
	for _, window := range []string{"admit", "dispatch", "finish", "progress"} {
		t.Run(window, func(t *testing.T) {
			_, j, a, f, d := setup(task.Codex)
			_, r := ownerRoute(t, j)
			s := ownedService(t, r, a, f, d)
			switch window {
			case "admit":
				j.failAdmit = true
			case "dispatch":
				f.dispatchErr = errors.New("unknown provider outcome")
			case "finish":
				j.failFinish = true
			case "progress":
				j.failProgress = true
				f.progress = []task.Reference{{ThreadID: "thread"}}
				f.ignoreProgressError = true
			}
			_, _ = s.Create(ctx, request(task.Codex))
			requireAbsent(t, r, true)
			calls := f.calls
			_, _ = s.Operation(ctx, OperationQuery{"create-1"})
			_, _ = s.Status(ctx, StatusQuery{"task-1"})
			_, _ = s.Create(ctx, request(task.Codex))
			if f.calls != calls {
				t.Fatal("unknown outcome retried")
			}
			// A settled status read can close the fence to known absence; it
			// never creates a positive projection, even after an ACK loss.
			if b, _ := current(r); b != nil {
				t.Fatal("read/replay reactivated admission")
			}
		})
	}
}

func TestRestartDoesNotRestorePersistedPositiveAdmission(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	_, old := ownerRoute(t, j)
	create(t, ownedService(t, old, a, f, d), task.Codex)
	_, restarted := ownerRoute(t, j)
	s := ownedService(t, restarted, a, f, d)
	requireAbsent(t, restarted, false)
	f.observation.Lifecycle, f.observation.Result = task.Running, ""
	_, _ = s.Operation(ctx, OperationQuery{"create-1"})
	_, _ = s.Status(ctx, StatusQuery{"task-1"})
	create(t, s, task.Codex) // Read receipt, not another provider dispatch.
	requireAbsent(t, restarted, false)
	if f.calls != 1 {
		t.Fatal("restart dispatched provider")
	}
	if _, err := s.Control(ctx, ControlCommand{"steer", "task-1", "steer", task.Message}); err == nil {
		t.Fatal("retained active snapshot admitted steering after restart")
	}
}

func TestFreshFollowupSelectionCannotResurrectOrAffectOldTurn(t *testing.T) {
	for _, provider := range []task.Provider{task.Codex, task.Claude} {
		t.Run(string(provider), func(t *testing.T) {
			_, j, a, f, d := setup(provider)
			o, old := ownerRoute(t, j)
			s := ownedService(t, old, a, f, d)
			create(t, s, provider)
			complete(t, s)
			before, _ := j.Read(ctx, "task-1")
			r, err := o.Select(selection(2, "followup-turn"))
			if err != nil {
				t.Fatal(err)
			}
			followup := ownedService(t, r, a, f, d)
			f.receipt.Reference = reference(provider, "turn-2")
			action := task.Continue
			if provider == task.Claude {
				action = task.Resume
			}
			if _, err := followup.Control(ctx, ControlCommand{"follow-up", "task-1", "follow up", action}); err != nil {
				t.Fatal(err)
			}
			requireActive(t, r)
			next := before.Task
			next.Lifecycle, next.Admission.State = task.Running, task.AdmissionActive
			if err := old.Observe(ctx, *before, next); err == nil {
				t.Fatal("old observation accepted")
			}
			old.Fence()
			if err := old.Revoke(ctx); err == nil {
				t.Fatal("old route revoked new turn")
			}
			requireActive(t, r)
			persisted, _ := j.Read(ctx, "task-1")
			if persisted.Task.Admission.Binding.TaskEpoch != 2 || persisted.Task.Reference != f.receipt.Reference {
				t.Fatalf("followup identity: %+v", persisted)
			}
		})
	}
}

func TestRevokeInvalidatesBeforeIOAndPreservesProviderEvidence(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	store := &blockedJournal{fakeJournal: j, invalidate: true, revokeEntered: make(chan struct{}), revokeRelease: make(chan struct{})}
	_, r := ownerRoute(t, store)
	s := ownedService(t, r, a, f, d)
	create(t, s, task.Codex)
	before, _ := j.Read(ctx, "task-1")
	done := make(chan error, 1)
	go func() { done <- r.Revoke(ctx) }()
	await(t, store.revokeEntered)
	requireAbsent(t, r, true) // Gate is free while persistence is blocked.
	close(store.revokeRelease)
	if err := awaitError(t, done); err != nil {
		t.Fatal(err)
	}
	requireAbsent(t, r, false)
	after, _ := j.Read(ctx, "task-1")
	if after.Task.Admission.State != task.AdmissionRevoked || after.Task.Reference != before.Task.Reference || after.Task.Lifecycle != task.Running || after.Pending != before.Pending {
		t.Fatalf("revoke changed provider evidence: %+v", after)
	}
	f.observation.Lifecycle, f.observation.Result = task.Running, ""
	_, _ = s.Status(ctx, StatusQuery{"task-1"})
	requireAbsent(t, r, false)
	if _, err := s.Control(ctx, ControlCommand{"steer", "task-1", "steer", task.Message}); err == nil {
		t.Fatal("revoked task admitted steering")
	}
}

func TestInFlightCompletionCannotPublishAfterFenceOrOverwriteRevoke(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	store := &blockedJournal{fakeJournal: j, finish: true, entered: make(chan struct{}), release: make(chan struct{}), invalidate: true, revokeEntered: make(chan struct{}), revokeRelease: make(chan struct{})}
	_, r := ownerRoute(t, store)
	s := ownedService(t, r, a, f, d)
	done := make(chan error, 1)
	go func() { _, err := s.Create(ctx, request(task.Codex)); done <- err }()
	await(t, store.entered)
	r.Fence() // Invalidate the publication token before releasing the writer.
	revoked := make(chan error, 1)
	go func() { revoked <- r.Revoke(ctx) }()
	close(store.release)
	if err := awaitError(t, done); err != nil {
		t.Fatal(err)
	}
	await(t, store.revokeEntered)
	if b, _ := current(r); b != nil {
		t.Fatal("late settled running receipt restored positive admission")
	}
	close(store.revokeRelease)
	if err := awaitError(t, revoked); err != nil {
		t.Fatal(err)
	}
	requireAbsent(t, r, false)
	persisted, _ := j.Read(ctx, "task-1")
	if persisted.Task.Admission.State != task.AdmissionRevoked {
		t.Fatalf("revoke lost: %+v", persisted)
	}
}

func TestPendingCompletionRetainsAlreadyDurableRevoke(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	_, r := ownerRoute(t, j)
	s := ownedService(t, r, a, f, d)
	// Revoke within the sole provider effect, after its launch intention was
	// settled but before the known running receipt reaches Finish.
	f.dispatch = func(func(task.Reference) error) {
		if err := r.Revoke(ctx); err != nil {
			t.Error(err)
		}
	}
	create(t, s, task.Codex)
	requireAbsent(t, r, false)
	snap, _ := j.Read(ctx, "task-1")
	op, _ := j.Lookup(ctx, "create-1")
	if snap.Task.Admission.State != task.AdmissionRevoked || snap.Pending != "" || !op.Settled || op.Receipt.State != task.Known {
		t.Fatalf("late finish: %+v %+v", snap, op)
	}
}

func TestRevokeDuringUnsettledAdmissionPreventsProviderCall(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	store := &blockedJournal{fakeJournal: j, admit: true, entered: make(chan struct{}), release: make(chan struct{})}
	_, r := ownerRoute(t, store)
	s := ownedService(t, r, a, f, d)
	done := make(chan error, 1)
	go func() { _, err := s.Create(ctx, request(task.Codex)); done <- err }()
	await(t, store.entered)
	r.Fence()
	close(store.release)
	if err := awaitError(t, done); !errors.Is(err, task.ErrUnknown) {
		t.Fatalf("unsettled launch: %v", err)
	}
	if f.calls != 0 {
		t.Fatal("fenced launch called provider")
	}
	if b, _ := current(r); b != nil {
		t.Fatal("stale admission completion restored positive")
	}
	if err := r.Revoke(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestAuthorityDenialAndLostRevokeACKRemainFenced(t *testing.T) {
	for _, window := range []string{"authority", "revoke"} {
		t.Run(window, func(t *testing.T) {
			_, j, a, f, d := setup(task.Codex)
			_, r := ownerRoute(t, j)
			s := ownedService(t, r, a, f, d)
			create(t, s, task.Codex)
			if window == "authority" {
				a.denied = true
				if _, err := s.Status(ctx, StatusQuery{"task-1"}); err == nil {
					t.Fatal("authority denial ignored")
				}
			} else {
				j.failFinish = true
				if err := r.Revoke(ctx); err == nil {
					t.Fatal("lost revoke ACK ignored")
				}
			}
			requireAbsent(t, r, true)
			_, _ = r.Read(ctx, "task-1")
			_, _ = r.Lookup(ctx, "create-1")
			requireAbsent(t, r, true)
		})
	}
}

func TestCancelClosesAdmissionWithoutClaimingProviderTermination(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	_, r := ownerRoute(t, j)
	s := ownedService(t, r, a, f, d)
	create(t, s, task.Codex)
	f.receipt.CancelRequested = true
	f.dispatch = func(func(task.Reference) error) { requireAbsent(t, r, false) }
	result, err := s.Control(ctx, ControlCommand{OperationID: "cancel", TaskID: "task-1", Action: task.Cancel})
	if err != nil || !result.Receipt.CancelRequested {
		t.Fatalf("cancel: %+v %v", result, err)
	}
	requireAbsent(t, r, false)
	snap, _ := j.Read(ctx, "task-1")
	if snap.Task.Lifecycle != task.Running || snap.Task.Admission.State != task.AdmissionRevoked {
		t.Fatalf("cancel treated as terminal: %+v", snap)
	}
}

func TestPrelaunchRevokeAndUnownedConstructorCannotIssueAdmission(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	_, r := ownerRoute(t, j)
	if err := r.Revoke(ctx); !errors.Is(err, task.ErrNotFound) {
		t.Fatal(err)
	}
	_, _ = ownedService(t, r, a, f, d).Create(ctx, request(task.Codex))
	if f.calls != 0 {
		t.Fatal("closed prelaunch epoch reused")
	}
	requireAbsent(t, r, true)
	_, other := ownerRoute(t, journal())
	s := newService(other, a, map[task.Provider]client.Provider{task.Codex: f}, d)
	_, _ = s.Create(ctx, request(task.Codex))
	if f.calls != 0 {
		t.Fatal("unowned service used owning journal")
	}
	requireAbsent(t, other, false)
}

func TestLegacyIntentFingerprintRemainsCompatible(t *testing.T) {
	i := task.Intent{OperationID: "create-1", TaskID: "task-1", Action: task.Create, Binding: binding(task.Codex), Parent: request(task.Codex).Parent}
	// This is the previously published persistent intention schema. Admission
	// must be absent for old preparation entries, including field order.
	legacy := struct {
		OperationID, TaskID, Digest string
		Action                      task.Action
		Binding                     task.Binding
		Parent                      task.Parent
		Expected                    task.Reference
	}{i.OperationID, i.TaskID, i.Digest, i.Action, i.Binding, i.Parent, i.Expected}
	want, _ := json.Marshal(struct {
		Intent  any
		Message string
	}{legacy, "bounded task"})
	s, _, _, _, _ := setup(task.Codex)
	if got := s.fingerprint(i, "bounded task", ""); got != sum(want) {
		t.Fatalf("legacy intention fingerprint changed: %s", got)
	}
	i.Admission = task.AdmissionBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task-1", TaskEpoch: 1, ParticipantID: "coding-participant", TurnID: "initiating-turn"}
	if s.fingerprint(i, "bounded task", "") == sum(want) {
		t.Fatal("owned intention omitted admission identity")
	}
}

func ExampleNewOwned() {
	// Concrete composition using a memory fixture, not production IO evidence.
	j := journal()
	o, _ := taskrepo.New(j, "task-1")
	r, _ := o.Select(selection(1, "initiating-turn"))
	a := &fakeAuthority{binding: binding(task.Codex)}
	f := &fakeProvider{caps: task.Capabilities{Create: true}, receipt: task.Receipt{State: task.Known, Reference: reference(task.Codex, "turn-1"), Lifecycle: task.Running}, observation: client.Observation{Reference: reference(task.Codex, "turn-1"), Lifecycle: task.Completed, Result: "final"}}
	s, _ := NewOwned(r, a, map[task.Provider]client.Provider{task.Codex: f}, nil, intent.Fingerprint, providerclient.NewProgress)
	controller, _ := admissioncap.New(r, r.Selection())
	contract := admissioncontract.New(controller)
	show := func() {
		_ = contract.WithCurrent(ctx, func(b *admissioncontract.Binding) error { fmt.Println(b != nil); return nil })
	}
	show()
	req := request(task.Codex)
	req.Parent = task.Parent{}
	_, _ = s.Create(ctx, req)
	show()
	_, _ = s.Result(ctx, ResultQuery{"task-1"})
	show()
	// Output:
	// false
	// true
	// false
}

// WithCurrent must not call the backing journal, even when an active value is
// required. Reads here are deliberately unavailable after launch publication.
type inspectionJournal struct {
	*fakeJournal
	forbidReads bool
}

func (j *inspectionJournal) Read(c context.Context, id string) (*repo.Snapshot, error) {
	if j.forbidReads {
		return nil, task.ErrUnavailable
	}
	return j.fakeJournal.Read(c, id)
}
func (j *inspectionJournal) Lookup(c context.Context, id string) (*repo.Operation, error) {
	if j.forbidReads {
		return nil, task.ErrUnavailable
	}
	return j.fakeJournal.Lookup(c, id)
}
func TestCurrentInspectionDoesNotUseJournalAndSerializesRevoke(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	store := &inspectionJournal{fakeJournal: j}
	_, r := ownerRoute(t, store)
	create(t, ownedService(t, r, a, f, d), task.Codex)
	store.forbidReads = true
	requireActive(t, r)
	store.forbidReads = false
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- r.WithCurrent(ctx, func(b *task.CurrentBinding) error {
			if b == nil {
				return task.ErrState
			}
			close(entered)
			<-release
			if *b != r.Selection() {
				return task.ErrIdentity
			}
			return nil
		})
	}()
	await(t, entered)
	revoked := make(chan error, 1)
	go func() { revoked <- r.Revoke(ctx) }()
	// Revoke may wait only on this no-IO callback before persistence. Once the
	// callback returns, the caller can perform a separate Computer update.
	close(release)
	if err := awaitError(t, done); err != nil {
		t.Fatal(err)
	}
	if err := awaitError(t, revoked); err != nil {
		t.Fatal(err)
	}
	requireAbsent(t, r, false)
}

func TestLostTerminalPublicationClosesCurrentAdmission(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	_, r := ownerRoute(t, j)
	s := ownedService(t, r, a, f, d)
	create(t, s, task.Codex)
	j.failObserve = true
	if _, err := s.Result(ctx, ResultQuery{"task-1"}); !errors.Is(err, task.ErrUnknown) {
		t.Fatal(err)
	}
	requireAbsent(t, r, true)
	if f.calls != 1 {
		t.Fatal("observation dispatched a second task")
	}
}

type corruptAdmissionJournal struct {
	*fakeJournal
	change func(*repo.Admission)
}

func (j *corruptAdmissionJournal) Admit(c context.Context, i task.Intent, v uint64, next task.Task) (*repo.Admission, error) {
	out, err := j.fakeJournal.Admit(c, i, v, next)
	if err == nil {
		j.change(out)
	}
	return out, err
}
func TestMalformedPersistenceAcknowledgementCannotAdmitProviderEffect(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*repo.Admission)
	}{
		{"task", func(a *repo.Admission) { a.Snapshot.Task.ID = "different-task" }},
		{"binding", func(a *repo.Admission) { a.Snapshot.Task.Binding.Model = "different-model" }},
		{"pending", func(a *repo.Admission) { a.Snapshot.Pending = "" }},
		{"revision", func(a *repo.Admission) { a.Snapshot.Revision = 0 }},
		{"settled", func(a *repo.Admission) { a.Operation.Settled = true }},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, j, a, f, d := setup(task.Codex)
			_, r := ownerRoute(t, &corruptAdmissionJournal{j, test.change})
			_, err := ownedService(t, r, a, f, d).Create(ctx, request(task.Codex))
			if !errors.Is(err, task.ErrUnknown) || f.calls != 0 {
				t.Fatalf("malformed admission: %v calls=%d", err, f.calls)
			}
			requireAbsent(t, r, true)
		})
	}
}

func TestRejectedProgressClosesAdmissionBeforeProviderReturns(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	_, r := ownerRoute(t, j)
	s := ownedService(t, r, a, f, d)
	f.dispatch = func(progress func(task.Reference) error) {
		// The provider ignores a contradictory lineage callback. Its later known
		// receipt cannot keep native admission open in the intervening window.
		if err := progress(task.Reference{SessionID: "foreign-session"}); !errors.Is(err, task.ErrIdentity) {
			t.Error(err)
		}
		requireAbsent(t, r, true)
	}
	result, err := s.Create(ctx, request(task.Codex))
	if err != nil || result.Receipt.State != task.Uncertain {
		t.Fatalf("invalid progress: %+v %v", result, err)
	}
	requireAbsent(t, r, true)
	op, _ := j.Lookup(ctx, "create-1")
	if op.Settled || op.Lineage != (task.Reference{}) {
		t.Fatalf("contradiction settled: %+v", op)
	}
}

func TestOwnedContinueExactRequiresFreshEpochAndKeepsProviderLineage(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	o, old := ownerRoute(t, j)
	s := ownedService(t, old, a, f, d)
	create(t, s, task.Codex)
	complete(t, s)
	req := ContinueExactCommand{"follow-up", "task-1", "next", "create-1"}
	if _, err := s.ContinueExact(ctx, req); !errors.Is(err, task.ErrState) {
		t.Fatal("closed epoch revived", err)
	}
	if f.calls != 1 {
		t.Fatal(f.calls)
	}
	r, err := o.Select(selection(2, "exact-followup-turn"))
	if err != nil {
		t.Fatal(err)
	}
	followup := ownedService(t, r, a, f, d)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	f.dispatch = func(func(task.Reference) error) {
		op, err := j.Lookup(ctx, req.OperationID)
		if err != nil || op == nil || op.Intent.Expected != reference(task.Codex, "turn-1") || op.Intent.Binding != a.binding || op.Intent.Admission.TaskEpoch != 2 || op.Intent.Admission.TurnID != "exact-followup-turn" || op.Intent.Admission.TurnID == old.Selection().TurnID {
			t.Fatal("exact dispatch or fresh trusted admission changed", op, err)
		}
		requireActive(t, r)
	}
	out, err := followup.ContinueExact(ctx, req)
	if err != nil || out.Receipt.State != task.Known || out.Receipt.Reference.ThreadID != "thread" || out.Receipt.Reference.TurnID != "turn-2" {
		t.Fatal(out, err)
	}
	if _, err := followup.ContinueExact(ctx, req); err != nil || f.calls != 2 {
		t.Fatal("owned replay dispatched", err)
	}
	f.dispatch = nil
	f.observation.Reference = f.receipt.Reference
	complete(t, followup)
	third, err := o.Select(selection(3, "third-farol-turn"))
	if err != nil {
		t.Fatal(err)
	}
	thirdService := ownedService(t, third, a, f, d)
	if _, err := thirdService.ContinueExact(ctx, ContinueExactCommand{"third", "task-1", "next", "create-1"}); !errors.Is(err, task.ErrIdentity) {
		t.Fatal("old parent replaced with latest", err)
	}
	if f.calls != 2 {
		t.Fatal(f.calls)
	}
	f.receipt.Reference = reference(task.Codex, "turn-3")
	out, err = thirdService.ContinueExact(ctx, ContinueExactCommand{"third", "task-1", "next", "follow-up"})
	if err != nil || out.Receipt.Reference != reference(task.Codex, "turn-3") || f.calls != 3 {
		t.Fatal(out, err)
	}
	stored, _ := j.Read(ctx, "task-1")
	if stored.Task.DispatchID != "third" || stored.Task.Binding != a.binding || stored.Task.Admission.Binding.TaskEpoch != 3 {
		t.Fatal(stored)
	}
}

func TestOwnedContinueExactUnknownDoesNotReactivateAdmission(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	o, old := ownerRoute(t, j)
	s := ownedService(t, old, a, f, d)
	create(t, s, task.Codex)
	complete(t, s)
	r, err := o.Select(selection(2, "unknown-followup-turn"))
	if err != nil {
		t.Fatal(err)
	}
	followup := ownedService(t, r, a, f, d)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	f.progress = []task.Reference{f.receipt.Reference}
	f.dispatchErr = errors.New("lost followup acknowledgement")
	req := ContinueExactCommand{"follow-up", "task-1", "next", "create-1"}
	out, err := followup.ContinueExact(ctx, req)
	if err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	requireAbsent(t, r, true)
	if replay, err := followup.ContinueExact(ctx, req); err != nil || replay.Receipt.State != task.Uncertain {
		t.Fatal(replay, err)
	}
	requireAbsent(t, r, true)
	third, err := o.Select(selection(3, "cannot-replay-turn"))
	if err != nil {
		t.Fatal(err)
	}
	thirdService := ownedService(t, third, a, f, d)
	if _, err := thirdService.ContinueExact(ctx, ContinueExactCommand{"new-key", "task-1", "next", "create-1"}); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("pending work replayed under fresh epoch", err)
	}
	if f.calls != 2 {
		t.Fatal("unknown effect duplicated", f.calls)
	}
	op, _ := j.Lookup(ctx, req.OperationID)
	if op.Settled || op.Lineage != reference(task.Codex, "turn-2") || op.Intent.Admission.TaskEpoch != 2 {
		t.Fatal(op)
	}
}

func TestOwnedResumeExactRequiresFreshEpochSameSessionNewInvocation(t *testing.T) {
	_, j, a, f, d := setup(task.Claude)
	o, old := ownerRoute(t, j)
	s := ownedService(t, old, a, f, d)
	create(t, s, task.Claude)
	complete(t, s)
	req := ResumeExactCommand{"follow-up", "task-1", "next", "create-1"}
	if _, err := s.ResumeExact(ctx, req); !errors.Is(err, task.ErrState) || f.calls != 1 {
		t.Fatal("closed epoch revived", err, f.calls)
	}
	r, err := o.Select(selection(2, "exact-resume-turn"))
	if err != nil {
		t.Fatal(err)
	}
	followup := ownedService(t, r, a, f, d)
	f.receipt.Reference = reference(task.Claude, "turn-2")
	f.progress = []task.Reference{f.receipt.Reference}
	f.dispatch = func(func(task.Reference) error) {
		op, err := j.Lookup(ctx, req.OperationID)
		if err != nil || op == nil || op.Intent.Action != task.Resume || op.Intent.Expected != reference(task.Claude, "turn-1") || op.Intent.Binding != a.binding || op.Intent.Admission.TaskEpoch != 2 || op.Intent.Admission.TurnID != "exact-resume-turn" || op.Intent.Admission.TurnID == old.Selection().TurnID {
			t.Fatal("resume changed selection/session or fresh admission", op, err)
		}
		requireActive(t, r)
	}
	out, err := followup.ResumeExact(ctx, req)
	if err != nil || out.Receipt.State != task.Known || out.Receipt.Reference.SessionID != "session" || out.Receipt.Reference.InvocationID != req.OperationID {
		t.Fatal(out, err)
	}
	requireActive(t, r)
	if replay, err := followup.ResumeExact(ctx, req); err != nil || *replay != *out || f.calls != 2 {
		t.Fatal("owned exact resume replay dispatched", replay, err)
	}
	f.dispatch = nil
	f.observation.Reference = f.receipt.Reference
	complete(t, followup)
	requireAbsent(t, r, false)
	stored, _ := j.Read(ctx, "task-1")
	if stored.Task.DispatchID != req.OperationID || stored.Task.Binding != a.binding || stored.Task.Admission.Binding.TaskEpoch != 2 || stored.Task.Reference != out.Receipt.Reference {
		t.Fatal(stored)
	}
}

func TestOwnedResumeExactUnknownDoesNotRegrantOrRepeatInvocation(t *testing.T) {
	_, j, a, f, d := setup(task.Claude)
	o, old := ownerRoute(t, j)
	s := ownedService(t, old, a, f, d)
	create(t, s, task.Claude)
	complete(t, s)
	r, err := o.Select(selection(2, "unknown-resume-turn"))
	if err != nil {
		t.Fatal(err)
	}
	followup := ownedService(t, r, a, f, d)
	f.receipt.Reference = reference(task.Claude, "turn-2")
	f.progress = []task.Reference{f.receipt.Reference}
	f.dispatchErr = errors.New("lost resume acknowledgement")
	req := ResumeExactCommand{"follow-up", "task-1", "next", "create-1"}
	out, err := followup.ResumeExact(ctx, req)
	if err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	requireAbsent(t, r, true)
	if replay, err := followup.ResumeExact(ctx, req); err != nil || replay.Receipt.State != task.Uncertain {
		t.Fatal(replay, err)
	}
	third, err := o.Select(selection(3, "cannot-repeat-resume"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ownedService(t, third, a, f, d).ResumeExact(ctx, ResumeExactCommand{"new-key", "task-1", "next", "create-1"}); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("unknown resume admitted under higher epoch", err)
	}
	op, _ := j.Lookup(ctx, req.OperationID)
	if op.Settled || op.Lineage != reference(task.Claude, "turn-2") || op.Intent.Admission.TaskEpoch != 2 || f.calls != 2 {
		t.Fatal("unknown resume duplicated or settled", op, f.calls)
	}
}

func TestBuildNeedsTheOriginalClientAndResumesNothing(t *testing.T) {
	original := &struct{ client.ProfileClient }{}
	turns := Turns{Fingerprint: intent.Fingerprint, Progress: providerclient.NewProgress, Budget: budget.New(time.Now, context.WithDeadline)}
	for name, build := range map[string]func() (capability.HandoffTurn, error){
		"no client": func() (capability.HandoffTurn, error) { return turns.Build(nil, nil, nil, false) },
		"no budget": func() (capability.HandoffTurn, error) {
			return Turns{}.Build(nil, original, nil, false)
		},
		"no route": func() (capability.HandoffTurn, error) { return turns.Build(nil, original, nil, true) },
	} {
		if built, err := build(); built != nil || err == nil {
			t.Fatal(name, built, err)
		}
	}
	if receipt, err := (turn{}).Apply(context.Background(), capability.HandoffEffect{Action: task.Resume}); err != task.ErrUnsupported || receipt != (task.Receipt{}) {
		t.Fatal(receipt, err)
	}
}
