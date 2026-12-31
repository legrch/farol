package handoff

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ways are agents that count what they are asked. Nothing of the saved route
// stands behind them.
type ways struct {
	e  *engine
	mu sync.Mutex
	// refused is what the journal grant of a folder answers, gone what the check
	// of its folders does.
	refused, gone map[string]error
	// missing is why no Codex is found for a binding, nil where one is.
	missing func(task.Binding) error
	// stale is what the recheck of an execute grant answers.
	stale error
	// slow has the look for a Codex last until its context ends, and outlived
	// says that it did not end in time.
	slow, outlived bool
	// journals counts the reading grants asked, begins has what each look for a
	// Codex may start and free whether the turnstile was free then.
	journals int
	begins   []bool
	free     []bool
}

// agents puts ways in the place of the engine's and takes the saved route away.
func (e *engine) agents() *ways {
	w := &ways{e: e, refused: map[string]error{}, gone: map[string]error{}}
	e.d.Agents, e.d.Work, e.published = w, w, task.ErrUnavailable
	return w
}

func (w *ways) read(binding task.Binding, control bool) *capability.HandoffGrant {
	return &capability.HandoffGrant{Origin: w.e.grant.Origin, Selection: selection{binding: binding}, Sandbox: "workspace-write", ApprovalPolicy: "never",
		ExpiresAt: w.e.grant.ExpiresAt, See: true, Control: control}
}

func (w *ways) Journal(_ context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.journals++
	if err := w.refused[binding.Writer.Path]; err != nil {
		return nil, err
	}
	grant := w.read(binding, false)
	grant.Authority = proofless{binding}
	grant.RecheckJournal = func(context.Context, task.Binding) error { return w.gone[binding.Writer.Path] }
	return grant, nil
}

func (w *ways) Stored(ctx context.Context, binding task.Binding, begin bool) (publication.Candidate, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.begins = append(w.begins, begin)
	if w.slow {
		select {
		case <-ctx.Done():
			return publication.Candidate{}, &codexdomain.Failure{Code: codexdomain.AgentPreparing}
		case <-time.After(5 * time.Second):
			w.outlived = true
		}
	}
	release := w.e.d.Lifetime.TryHold(ctx)
	w.free = append(w.free, release != nil)
	if release != nil {
		release()
	}
	if w.missing != nil {
		if err := w.missing(binding); err != nil {
			return publication.Candidate{}, err
		}
	}
	return publication.Candidate{Binding: binding}, nil
}

func (w *ways) Execute(_ context.Context, candidate publication.Candidate) (*capability.HandoffGrant, error) {
	grant := w.read(candidate.Binding, true)
	grant.Authority = rechecked{w}
	grant.Capabilities = task.Capabilities{Create: true, Continue: true, Message: true, Cancel: true}
	return grant, nil
}

func (w *ways) looks() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.begins)
}

type rechecked struct{ w *ways }

func (r rechecked) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return task.Binding{}, task.ErrUnavailable
}
func (r rechecked) Recheck(context.Context, task.Binding) error { return r.w.stale }

// elsewhere starts a second engine over another folder, whose task is stored
// beside the first. It answers that engine and both task IDs.
func elsewhere(t *testing.T, ended bool) (e *engine, first, second string) {
	t.Helper()
	e = start(t)
	first = e.created("op")
	if ended {
		e.codex.end("op", task.Completed, "done")
		e.status(first)
	}
	e.stop()
	other := e.grant
	chosen := other.Selection.(selection)
	chosen.binding.ProjectID = "another"
	chosen.binding.Project = task.Root{Path: "/fixture/other", Device: "1", Inode: "3", GitCommonDirectory: "/fixture/other/.git"}
	chosen.binding.Writer = chosen.binding.Project
	other.Selection = chosen
	e = e.run(other)
	effect := creating("second")
	effect.ProjectID = "another"
	out, err := forCaller(e.Service, allowed).Create(context.Background(), effect)
	if err != nil {
		t.Fatal(err)
	}
	second = out.TaskID
	if ended {
		e.codex.end("second", task.Completed, "done")
		e.status(second)
	}
	return e, first, second
}

func listedIDs(t *testing.T, e *engine) []string {
	t.Helper()
	var ids []string
	for _, row := range e.rows() {
		ids = append(ids, row.TaskID)
	}
	return ids
}

func TestEachRowIsReadUnderItsOwnBinding(t *testing.T) {
	e, first, second := elsewhere(t, true)
	w := e.agents()
	ctx := context.Background()
	call := forCaller(e.Service, allowed)
	if ids := listedIDs(t, e); len(ids) != 2 || w.journals != 2 {
		t.Fatal(ids, w.journals)
	}
	for _, refusal := range []error{task.ErrAgentWorkspace, task.ErrIdentity} {
		w.refused["/fixture/project"] = refusal
		if ids := listedIDs(t, e); len(ids) != 1 || ids[0] != second {
			t.Fatal(ids)
		}
		_, status := call.Status(ctx, StatusQuery{TaskID: first})
		_, result := call.Result(ctx, ResultQuery{TaskID: first, DispatchID: "op"})
		_, operation := call.Operation(ctx, OperationQuery{OperationID: "op"})
		if status != task.ErrNotFound || result != task.ErrNotFound || operation != task.ErrNotFound {
			t.Fatal(status, result, operation)
		}
		if out, err := call.Result(ctx, ResultQuery{TaskID: second, DispatchID: "second"}); err != nil || out.Text != "done" {
			t.Fatal(out, err)
		}
	}
	// A publication that cannot be asked is no refusal of one row.
	w.refused["/fixture/project"] = task.ErrFullAccess
	if _, err := call.List(ctx, ListQuery{}); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	if _, err := call.Status(ctx, StatusQuery{TaskID: first}); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}

func TestAListAsksOnceForEachBindingAndKeepsTheRowsBesideAGoneFolder(t *testing.T) {
	e := start(t)
	for _, operation := range []string{"one", "two"} {
		e.created(operation)
		e.codex.end(operation, task.Completed, "")
	}
	w := e.agents()
	if ids := listedIDs(t, e); len(ids) != 2 || w.journals != 1 {
		t.Fatal(ids, w.journals)
	}
	e, _, second := elsewhere(t, true)
	w = e.agents()
	w.gone["/fixture/project"] = task.ErrIdentity
	if ids := listedIDs(t, e); len(ids) != 1 || ids[0] != second {
		t.Fatal(ids)
	}
}

// stubbed is a journal with one row that no create of these tests could store.
type stubbed struct {
	repo.ProfileJournal
	row repo.Snapshot
}

func (s stubbed) List(context.Context) ([]repo.ProfileTask, error) {
	return []repo.ProfileTask{{Snapshot: s.row}}, nil
}
func (s stubbed) Read(context.Context, string) (*repo.Snapshot, error) { return &s.row, nil }

func TestARowThatIsNotOursIsNeverAskedAbout(t *testing.T) {
	for name, change := range map[string]func(*task.Task){
		"owner":    func(t *task.Task) { t.Admission.Binding.OwnerID = "another" },
		"chat":     func(t *task.Task) { t.Parent = task.Parent{ThreadID: "chat", TurnID: "turn"} },
		"provider": func(t *task.Task) { t.Binding.Provider = task.Claude },
	} {
		e := start(t)
		id := e.created("op")
		row, err := e.store.Read(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		w := e.agents()
		change(&row.Task)
		e.d.Journal = stubbed{e.d.Journal, *row}
		_, status := forCaller(e.Service, allowed).Status(context.Background(), StatusQuery{TaskID: id})
		if rows := e.rows(); len(rows) != 0 || status != task.ErrNotFound || w.journals != 0 || w.looks() != 0 {
			t.Fatal(name, rows, status, w.journals)
		}
	}
}

// A folder that is withdrawn between the look and the answer withholds it.
func TestAFolderWithdrawnDuringAReadWithholdsTheAnswer(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.agents()
	e.codex.seen = func() { w.gone["/fixture/project"] = task.ErrIdentity }
	if out, err := forCaller(e.Service, allowed).Status(context.Background(), StatusQuery{TaskID: id}); out != nil || err == nil {
		t.Fatal(out, err)
	}
}

// The origin of a reading grant is that of this lifetime, as of any other.
func TestAReadingGrantOfAnotherLifetimeTellsNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.agents()
	e.grant.Origin = codexdomain.ProfileOrigin{ProfileID: "other", BackendGeneration: "generation", OwnerID: "owner"}
	if _, err := forCaller(e.Service, allowed).Status(context.Background(), StatusQuery{TaskID: id}); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}

// A folder that the participant may not read hides its own rows. For the saved
// route it is the only folder, so there is no handoff.
func TestAFolderTheParticipantMayNotReadHidesItsRowsAlone(t *testing.T) {
	e, first, second := elsewhere(t, true)
	e.agents()
	e.project = func(_ context.Context, project publication.AgentProject) (bool, error) {
		if project.Root == "/fixture/other" {
			return false, task.ErrAgentWorkspace
		}
		return true, nil
	}
	if ids := listedIDs(t, e); len(ids) != 1 || ids[0] != first {
		t.Fatal(ids)
	}
	if _, err := forCaller(e.Service, allowed).Status(context.Background(), StatusQuery{TaskID: second}); err != task.ErrNotFound {
		t.Fatal(err)
	}
}

func TestTheSavedRouteOfAFolderThatMayNotBeReadIsUnavailable(t *testing.T) {
	e := start(t)
	e.project = func(context.Context, publication.AgentProject) (bool, error) { return false, task.ErrAgentWorkspace }
	if _, err := forCaller(e.Service, allowed).Create(context.Background(), creating("op")); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}
