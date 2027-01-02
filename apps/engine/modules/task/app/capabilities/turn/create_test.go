package turn

import (
	"context"
	"errors"
	"sync"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Real Task service/owner and shipping invocation/parser; only provider output
// and memory journal are scripted. No CLI/process/model/native boundary runs.

type queuedModelAuthority struct {
	mu         sync.Mutex
	configured task.Binding
	authorized task.Binding
	denied     bool
	resolves   int
}

func (a *queuedModelAuthority) Resolve(context.Context, task.Selection) (task.Binding, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.resolves++
	return a.configured, nil
}

func (a *queuedModelAuthority) Recheck(_ context.Context, b task.Binding) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.denied || b != a.authorized {
		return domain.ErrState
	}
	return nil
}

type scriptedProvider struct {
	selected task.Binding
	calls    int
	lostAck  bool
	model    string
	reported string
	current  func() (*task.CurrentBinding, error)
	admitted *task.CurrentBinding
}

func (p *scriptedProvider) Supports(_ context.Context, b task.Binding) (task.Capabilities, error) {
	if b != p.selected {
		return task.Capabilities{}, domain.ErrIdentity
	}
	return task.Capabilities{
		Create:   true,
		Continue: true,
	}, nil
}

func (p *scriptedProvider) DispatchObserved(c context.Context, d clientport.Dispatch, record func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	if d.Intent.Binding != p.selected || d.Message != "bounded task" {
		return task.Receipt{}, errors.New("SCRIPTED_CLAUDE_INVOCATION_REFUSED")
	}
	var err error
	p.admitted, err = p.current()
	if err != nil || p.admitted == nil {
		return task.Receipt{}, domain.ErrState
	}
	p.calls++
	p.model = d.Intent.Binding.Model
	if p.lostAck {
		return task.Receipt{State: task.Uncertain}, nil
	}
	p.reported = p.model
	ref := reference(task.Codex, "turn-1")
	if err := record(ref); err != nil {
		return task.Receipt{State: task.Uncertain}, err
	}
	return task.Receipt{
		State:     task.Known,
		Reference: ref,
		Lifecycle: task.Running,
	}, nil
}

func (p *scriptedProvider) Observe(context.Context, task.Binding, task.Reference) (clientport.Observation, error) {
	return clientport.Observation{}, domain.ErrUnsupported
}

func queued(t *testing.T, j repoport.AdmissionJournal) (driven, *queuedModelAuthority, *scriptedProvider) {
	t.Helper()
	_, r := ownerRoute(t, j)
	b := binding(task.Codex)
	b.Model = "fixture-model-a"
	b.Writer.Path = "/fixture/writer"
	a := &queuedModelAuthority{
		configured: b,
		authorized: b,
	}
	p := &scriptedProvider{
		selected: b,
		current:  func() (*task.CurrentBinding, error) { return current(r) },
	}
	s, err := build(r, a, p, true)
	if err != nil {
		t.Fatal(err)
	}
	return s, a, p
}

func TestSelectionAcrossDispatchBarrierRetainsModelOrBlocksBeforeEffect(t *testing.T) {
	for _, denied := range []bool{false, true} {
		t.Run(map[bool]string{
			false: "still-authorized",
			true:  "revoked",
		}[denied], func(t *testing.T) {
			base := journal()
			j := &blockedJournal{
				fakeJournal: base,
				admit:       true,
				entered:     make(chan struct{}),
				release:     make(chan struct{}),
			}
			s, a, p := queued(t, j)
			done := make(chan error, 1)
			var out *answer
			go func() { var err error; out, err = s.Create(ctx, request(task.Codex)); done <- err }()
			await(t, j.entered)
			a.mu.Lock()
			a.configured.Model = "fixture-model-b"
			a.configured.ConfigDigest = "config-b"
			a.denied = denied
			a.mu.Unlock()
			close(j.release)
			if err := awaitError(t, done); err != nil {
				t.Fatal(err)
			}
			if denied {
				if p.calls != 0 || out.Receipt.State != task.Rejected {
					t.Fatal("stale readiness reached provider", out, p.calls)
				}
			} else {
				if p.calls != 1 || p.model != "fixture-model-a" || p.reported != "fixture-model-a" || p.admitted.TaskEpoch != 1 {
					t.Fatal("queued selection silently changed", p)
				}
			}
			if a.resolves != 1 {
				t.Fatal("settings re-resolved after wait")
			}
			snapshot, _ := base.Read(ctx, "task-1")
			if snapshot.Task.Binding().Model != "fixture-model-a" {
				t.Fatal("historical binding rewritten")
			}
		})
	}
}

func TestUnknownDoesNotReresolveOrSendInputUnderNewModel(t *testing.T) {
	j := journal()
	s, a, p := queued(t, j)
	p.lostAck = true
	first, err := s.Create(ctx, request(task.Codex))
	if err != nil || first.Receipt.State != task.Uncertain {
		t.Fatal(first, err)
	}
	a.mu.Lock()
	a.configured.Model = "fixture-model-b"
	a.mu.Unlock()
	again, err := s.Create(ctx, request(task.Codex))
	if err != nil || again.Receipt.State != task.Uncertain || p.calls != 1 || a.resolves != 1 {
		t.Fatal("lost ACK retried/resolved", again, err)
	}
	if _, err := s.change(ctx, command{
		OperationID: "resume-after-unknown",
		TaskID:      "task-1",
		Message:     "bounded task",
		Action:      task.Continue,
	}); err == nil {
		t.Fatal("unknown resume admitted")
	}
	if _, err := s.change(ctx, command{
		OperationID: "active-input",
		TaskID:      "task-1",
		Message:     "steer",
		Action:      task.Message,
	}); err == nil {
		t.Fatal("active input admitted")
	}
	if p.calls != 1 {
		t.Fatal("unknown repaired through another operation")
	}
	if p.reported != "" {
		t.Fatal("configured model became observed after lost reply")
	}
}

func TestKnownRunningTurnWithoutInputRefusesActiveInputBeforeAnotherFixtureSubmission(t *testing.T) {
	s, _, p := queued(t, journal())
	out, err := s.Create(ctx, request(task.Codex))
	if err != nil || out.Receipt.State != task.Known {
		t.Fatal(out, err)
	}
	_, err = s.change(ctx, command{
		OperationID: "active-input",
		TaskID:      "task-1",
		Message:     "steer",
		Action:      task.Message,
	})
	if !errors.Is(err, domain.ErrUnsupported) || p.calls != 1 {
		t.Fatal("active input became another invocation", err, p.calls)
	}
}

func TestUnknownRequestedModelAliasOrEffortStartsNoFixtureSubmission(t *testing.T) {
	for _, field := range []string{"alias", "effort"} {
		t.Run(field, func(t *testing.T) {
			s, _, p := queued(t, journal())
			req := request(task.Codex)
			if field == "alias" {
				req.Selection.ModelAlias = "unknown-alias"
			} else {
				req.Selection.Effort = "unsupported-effort"
			}
			if _, err := s.Create(ctx, req); err == nil || p.calls != 0 {
				t.Fatal("unresolved request reached provider", err, p.calls)
			}
		})
	}
}

func TestCreateRefusesMalformedCommandBeforeAnyProviderWork(t *testing.T) {
	for name, mutate := range map[string]func(*createCommand){
		"operation id": func(c *createCommand) { c.OperationID = "" },
		"task id":      func(c *createCommand) { c.TaskID = "" },
		"message":      func(c *createCommand) { c.Message = "" },
	} {
		t.Run(name, func(t *testing.T) {
			s, j, _, p := setup(task.Codex)
			cmd := request(task.Codex)
			mutate(&cmd)
			if out, err := s.Create(ctx, cmd); out != nil || !errors.Is(err, domain.ErrInvalid) {
				t.Fatalf("malformed create accepted: %+v %v", out, err)
			}
			if p.calls != 0 || len(j.ops) != 0 {
				t.Fatalf("refused create had effects: calls=%d ops=%d", p.calls, len(j.ops))
			}
		})
	}
}

func TestResolveRequiresValidMatchingAuthority(t *testing.T) {
	s, _, a, _ := setup(task.Codex)
	q := request(task.Codex).Selection
	if out, err := s.resolve(ctx, q); err != nil || out.Binding != a.binding {
		t.Fatal(out, err)
	}
	q.WorkspaceID = "other"
	if out, err := s.resolve(ctx, q); err != domain.ErrIdentity || out != nil {
		t.Fatal(out, err)
	}
	q.WorkspaceID = a.binding.WorkspaceID
	a.binding.HostID = ""
	if out, err := s.resolve(ctx, q); err != domain.ErrIdentity || out != nil {
		t.Fatal(out, err)
	}
}

func TestCreateRetainsExactBindingAndReplaysWithoutProvider(t *testing.T) {
	for _, p := range []task.Provider{task.Codex} {
		t.Run(string(p), func(t *testing.T) {
			s, j, a, f := setup(p)
			create(t, s, p)
			a.binding.Model = "different-current-model"
			create(t, s, p)
			snapshot, _ := j.Read(ctx, "task-1")
			if f.calls != 1 || snapshot.Task.Binding().Model != "installed-model" {
				t.Fatal("binding/replay changed")
			}
			req := request(p)
			req.Message = "changed"
			if _, err := s.Create(ctx, req); !errors.Is(err, domain.ErrConflict) {
				t.Fatal(err)
			}
		})
	}
}

func TestConcurrentCreatesDispatchOnceThroughService(t *testing.T) {
	s, _, _, f := setup(task.Codex)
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

func TestATurnOfAnotherProviderIsUnavailable(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	a.binding = binding(task.Claude)
	s := newService(j, a, f)
	if out, err := s.Create(ctx, request(task.Claude)); out != nil || err != domain.ErrUnavailable || len(j.ops) != 0 || f.calls != 0 {
		t.Fatal(out, err, f.calls)
	}
}
