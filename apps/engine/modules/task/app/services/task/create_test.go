package task

// Real Task service/owner and shipping invocation/parser; only provider output
// and memory journal are scripted. No CLI/process/model/native boundary runs.
import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
)

type queuedModelAuthority struct {
	mu                     sync.Mutex
	configured, authorized task.Binding
	denied                 bool
	resolves               int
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
		return task.ErrState
	}
	return nil
}
func (a *queuedModelAuthority) RecheckParent(context.Context, task.Parent) error { return nil }

type scriptedClaudeProvider struct {
	selected task.Binding
	calls    int
	lostAck  bool
	model    string
	reported string
	current  func() (*task.CurrentBinding, error)
	admitted *task.CurrentBinding
}

func (p *scriptedClaudeProvider) Supports(_ context.Context, b task.Binding) (task.Capabilities, error) {
	if b != p.selected {
		return task.Capabilities{}, task.ErrIdentity
	}
	return task.Capabilities{Create: true, Resume: true}, nil
}
func (p *scriptedClaudeProvider) DispatchObserved(c context.Context, d client.Dispatch, record func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	if d.Intent.Binding != p.selected || d.Message != "bounded task" {
		return task.Receipt{}, errors.New("SCRIPTED_CLAUDE_INVOCATION_REFUSED")
	}
	var err error
	p.admitted, err = p.current()
	if err != nil || p.admitted == nil {
		return task.Receipt{}, task.ErrState
	}
	p.calls++
	p.model = d.Intent.Binding.Model
	if p.lostAck {
		return task.Receipt{State: task.Uncertain}, nil
	}
	p.reported = p.model
	ref := task.Reference{SessionID: "12345678-1234-1234-1234-123456789abc", InvocationID: d.Intent.OperationID}
	if err := record(ref); err != nil {
		return task.Receipt{State: task.Uncertain}, err
	}
	return task.Receipt{State: task.Known, Reference: ref, Lifecycle: task.Running}, nil
}
func (p *scriptedClaudeProvider) Observe(context.Context, task.Binding, task.Reference) (client.Observation, error) {
	return client.Observation{}, task.ErrUnsupported
}
func queuedClaude(t *testing.T, j repo.AdmissionJournal) (*Service, *queuedModelAuthority, *scriptedClaudeProvider) {
	t.Helper()
	_, r := ownerRoute(t, j)
	b := binding(task.Claude)
	b.Model = "fixture-model-a"
	b.Writer.Path = "/fixture/writer"
	a := &queuedModelAuthority{configured: b, authorized: b}
	p := &scriptedClaudeProvider{selected: b, current: func() (*task.CurrentBinding, error) { return current(r) }}
	s, err := NewOwned(r, a, map[task.Provider]client.Provider{task.Claude: p}, intent.Fingerprint, providerclient.NewProgress)
	if err != nil {
		t.Fatal(err)
	}
	return s, a, p
}
func TestClaudeSelectionAcrossDispatchBarrierRetainsModelOrBlocksBeforeEffect(t *testing.T) {
	for _, denied := range []bool{false, true} {
		t.Run(map[bool]string{false: "still-authorized", true: "revoked"}[denied], func(t *testing.T) {
			base := journal()
			j := &blockedJournal{fakeJournal: base, admit: true, entered: make(chan struct{}), release: make(chan struct{})}
			s, a, p := queuedClaude(t, j)
			done := make(chan error, 1)
			var out *CreateResult
			go func() { var err error; out, err = s.Create(ctx, request(task.Claude)); done <- err }()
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
			if snapshot.Task.Binding.Model != "fixture-model-a" {
				t.Fatal("historical binding rewritten")
			}
		})
	}
}
func TestClaudeUnknownDoesNotReresolveOrSendInputUnderNewModel(t *testing.T) {
	j := journal()
	s, a, p := queuedClaude(t, j)
	p.lostAck = true
	first, err := s.Create(ctx, request(task.Claude))
	if err != nil || first.Receipt.State != task.Uncertain {
		t.Fatal(first, err)
	}
	a.mu.Lock()
	a.configured.Model = "fixture-model-b"
	a.mu.Unlock()
	again, err := s.Create(ctx, request(task.Claude))
	if err != nil || again.Receipt.State != task.Uncertain || p.calls != 1 || a.resolves != 1 {
		t.Fatal("lost ACK retried/resolved", again, err)
	}
	if _, err := s.control(ctx, mutationCommand{OperationID: "resume-after-unknown", TaskID: "task-1", Message: "bounded task", Action: task.Resume}, ""); err == nil {
		t.Fatal("unknown resume admitted")
	}
	if _, err := s.control(ctx, mutationCommand{OperationID: "active-input", TaskID: "task-1", Message: "steer", Action: task.Message}, ""); err == nil {
		t.Fatal("active input admitted")
	}
	if p.calls != 1 {
		t.Fatal("unknown repaired through another operation")
	}
	if p.reported != "" {
		t.Fatal("configured model became observed after lost reply")
	}
}

func TestKnownRunningClaudeRefusesActiveInputBeforeAnotherFixtureSubmission(t *testing.T) {
	s, _, p := queuedClaude(t, journal())
	out, err := s.Create(ctx, request(task.Claude))
	if err != nil || out.Receipt.State != task.Known {
		t.Fatal(out, err)
	}
	_, err = s.control(ctx, mutationCommand{OperationID: "active-input", TaskID: "task-1", Message: "steer", Action: task.Message}, "")
	if !errors.Is(err, task.ErrUnsupported) || p.calls != 1 {
		t.Fatal("active input became another invocation", err, p.calls)
	}
}
func TestUnknownRequestedModelAliasOrEffortStartsNoFixtureSubmission(t *testing.T) {
	for _, field := range []string{"alias", "effort"} {
		t.Run(field, func(t *testing.T) {
			s, _, p := queuedClaude(t, journal())
			req := request(task.Claude)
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
	for name, mutate := range map[string]func(*CreateCommand){
		"operation id": func(c *CreateCommand) { c.OperationID = "" },
		"task id":      func(c *CreateCommand) { c.TaskID = "" },
		"message":      func(c *CreateCommand) { c.Message = "" },
	} {
		t.Run(name, func(t *testing.T) {
			s, j, _, p := setup(task.Codex)
			cmd := request(task.Codex)
			mutate(&cmd)
			if out, err := s.Create(ctx, cmd); out != nil || !errors.Is(err, task.ErrInvalid) {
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
	if out, err := s.resolve(ctx, q); err != task.ErrIdentity || out != nil {
		t.Fatal(out, err)
	}
	q.WorkspaceID = a.binding.WorkspaceID
	a.binding.HostID = ""
	if out, err := s.resolve(ctx, q); err != task.ErrIdentity || out != nil {
		t.Fatal(out, err)
	}
}
