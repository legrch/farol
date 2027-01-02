package handofffixture

import (
	"context"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Ways are agents that count what they are asked. Nothing of the saved route
// stands behind them.
type Ways struct {
	e  *Engine
	mu sync.Mutex
	// Refused is what the journal grant of a folder answers, Gone what the check
	// of its folders does.
	Refused map[string]error
	Gone    map[string]error
	// Missing is why no Codex is found for a binding, nil where one is.
	Missing func(task.Binding) error
	// Stale is what the recheck of an execute grant answers.
	Stale error
	// Slow has the look for a Codex last until its context ends, and Outlived
	// says that it did not end in time.
	Slow     bool
	Outlived bool
	// Journals counts the reading grants asked, Begins has what each look for a
	// Codex may start and Free whether the turnstile was free then.
	Journals int
	// Executed counts the grants of work asked for a Codex.
	Executed int
	Begins   []bool
	Free     []bool
}

// Ways puts agents in the place of the engine's and takes the saved route away.
func (e *Engine) Ways() *Ways {
	w := &Ways{
		e:       e,
		Refused: map[string]error{},
		Gone:    map[string]error{},
	}
	e.Agency.AgentGrants, e.Agency.AgentWork, e.Published = w, w, domain.ErrUnavailable
	return w
}

func (w *Ways) read(binding task.Binding, control bool) *capabilityport.HandoffGrant {
	return &capabilityport.HandoffGrant{
		Origin:         w.e.Grant.Origin,
		Selection:      Selection{Bound: binding},
		Sandbox:        "workspace-write",
		ApprovalPolicy: "never",
		ExpiresAt:      w.e.Grant.ExpiresAt,
		See:            true,
		Control:        control,
	}
}

func (w *Ways) Journal(_ context.Context, binding task.Binding) (*capabilityport.HandoffGrant, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.Journals++
	if err := w.Refused[binding.Writer.Path]; err != nil {
		return nil, err
	}
	grant := w.read(binding, false)
	grant.Authority = Proofless{binding}
	grant.RecheckJournal = func(context.Context, task.Binding) error { return w.Gone[binding.Writer.Path] }
	return grant, nil
}

func (w *Ways) Stored(ctx context.Context, input capabilityport.StoredParams) (publication.Candidate, error) {
	binding, begin := input.Binding, input.Begin

	w.mu.Lock()
	defer w.mu.Unlock()
	w.Begins = append(w.Begins, begin)
	if w.Slow {
		select {
		case <-ctx.Done():
			return publication.Candidate{}, &domain.CodexFailure{Code: codex.AgentPreparing}
		case <-time.After(5 * time.Second):
			w.Outlived = true
		}
	}
	release := w.e.Served.TryHold(ctx)
	w.Free = append(w.Free, release != nil)
	if release != nil {
		release()
	}
	if w.Missing != nil {
		if err := w.Missing(binding); err != nil {
			return publication.Candidate{}, err
		}
	}
	return publication.Candidate{Binding: binding}, nil
}

func (w *Ways) Execute(_ context.Context, candidate publication.Candidate) (*capabilityport.HandoffGrant, error) {
	w.mu.Lock()
	w.Executed++
	w.mu.Unlock()
	grant := w.read(candidate.Binding, true)
	grant.Authority = rechecked{w}
	grant.Capabilities = task.Capabilities{
		Create:   true,
		Continue: true,
		Message:  true,
		Cancel:   true,
	}
	return grant, nil
}

// Looks counts the looks for a Codex.
func (w *Ways) Looks() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.Begins)
}

type rechecked struct {
	w *Ways
}

func (r rechecked) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return task.Binding{}, domain.ErrUnavailable
}
func (r rechecked) Recheck(context.Context, task.Binding) error { return r.w.Stale }

// OwnerWay is the engine's way for its owner: the granted selection under both
// rights, whatever the connector is granted.
type OwnerWay struct {
	E     *Engine
	Gone  bool
	Asked int
	// Only is the way that only stops, nil for none.
	Only    *capabilityport.HandoffGrant
	Reduced int
	// Reachable says that Codex can be looked for, and Sought counts every ask of
	// the way that looks.
	Reachable bool
	Sought    int
}

func (w *OwnerWay) Reaches() bool {
	return w.Reachable
}

func (w *OwnerWay) Stopping(_ context.Context, binding task.Binding) (*capabilityport.HandoffGrant, error) {
	w.Sought++
	if w.Only == nil || binding != w.Only.Selection.Binding() {
		return nil, domain.ErrUnavailable
	}
	w.Reduced++
	grant := *w.Only
	return &grant, nil
}

// StopsOnly gives the owner the way that only stops, beside the live one.
func (w *OwnerWay) StopsOnly() *OwnerWay {
	grant := w.E.Grant
	binding := grant.Selection.Binding()
	grant.See, grant.Control, grant.Capabilities = true, true, task.Capabilities{Cancel: true}
	grant.Selection, grant.Authority = Selection{
		Bound:    binding,
		Approval: "stop only",
	}, Proofless{binding}
	w.Only = &grant
	return w
}

func (w *OwnerWay) Owner(_ context.Context, binding task.Binding) (*capabilityport.HandoffGrant, error) {
	w.Asked++
	grant := w.E.Grant
	if w.Gone || binding != grant.Selection.Binding() {
		return nil, domain.ErrUnavailable
	}
	grant.See, grant.Control, grant.Authority = true, true, Approval{
		e:        w.E,
		selected: grant.Selection,
	}
	return &grant, nil
}

// ProjectID is the ID under which a binding's project is listed.
func ProjectID(binding task.Binding) string {
	return publication.Candidate{Binding: binding}.ID()
}

// Creating is the start of a task in the listed project of the saved route.
func Creating(operationID string) capabilityport.HandoffCreation {
	return capabilityport.HandoffCreation{
		OperationID: operationID,
		ProjectID:   ProjectID(Grant().Selection.Binding()),
		Revision:    Head,
		Message:     "do the work",
	}
}

// Following is a message or a continue after the named turn.
func Following(action task.Action, taskID, dispatchID, operationID string) capabilityport.HandoffEffect {
	return capabilityport.HandoffEffect{
		Action:      action,
		OperationID: operationID,
		TaskID:      taskID,
		DispatchID:  dispatchID,
		Message:     "and this",
	}
}

// Stopping is a stop of the named turn.
func Stopping(taskID, dispatchID, operationID string) capabilityport.HandoffEffect {
	return capabilityport.HandoffEffect{
		Action:      task.Cancel,
		OperationID: operationID,
		TaskID:      taskID,
		DispatchID:  dispatchID,
	}
}

// Created starts a task, sees it known and has its running turn report once. A
// repeat sends nothing and reports nothing.
func (e *Engine) Created(operationID string) string {
	e.T.Helper()
	before := e.Codex.Sent()
	created, err := e.Effects.Create(context.Background(), capabilityport.CreateParams{
		Party:    e.Party(Allowed),
		Creation: Creating(operationID),
	})
	if err != nil {
		e.T.Fatal(err)
	}
	taskID, receipt := created.TaskID, created.Receipt
	if receipt.State != task.Known {
		e.T.Fatal("create", taskID, receipt, err)
	}
	if e.Codex.Sent() == before {
		return taskID
	}
	if err := e.Codex.Report(operationID, task.ExecutionEvent{
		EventID: "tool",
		Kind:    task.ToolStarted,
		ItemID:  "item",
	}); err != nil {
		e.T.Fatal("the running turn lost its connection", err)
	}
	return taskID
}

// Elsewhere starts a second engine over another folder, whose task is stored
// beside the first. It answers that engine and both task IDs.
func Elsewhere(t *testing.T) (e *Engine, first, second string) {
	t.Helper()
	e = Start(t)
	first = e.Created("op")
	e.Stop()
	other := e.Grant
	chosen := other.Selection.(Selection)
	chosen.Bound.ProjectID = "another"
	chosen.Bound.Project = task.Root{
		Path:               "/fixture/other",
		Device:             "1",
		Inode:              "3",
		GitCommonDirectory: "/fixture/other/.git",
	}
	chosen.Bound.Writer = chosen.Bound.Project
	other.Selection = chosen
	e = e.Run(other)
	creation := Creating("second")
	creation.ProjectID = ProjectID(chosen.Bound)
	created, err := e.Effects.Create(context.Background(), capabilityport.CreateParams{
		Party:    e.Party(Allowed),
		Creation: creation,
	})
	if err != nil {
		t.Fatal(err)
	}
	second = created.TaskID
	return e, first, second
}
