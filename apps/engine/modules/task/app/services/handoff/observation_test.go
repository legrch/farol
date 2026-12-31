package handoff

import (
	"context"
	"slices"
	"testing"
	"time"

	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestOnlyAnUnsettledRowOrEvidenceAsksForACodex(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.agents()
	ctx := context.Background()
	call := forCaller(e.Service, allowed)
	// Running: once, with a start allowed, before the turnstile.
	if s := e.status(id); !s.Observed || !slices.Equal(w.begins, []bool{true}) || !slices.Equal(w.free, []bool{true}) {
		t.Fatal(s, w.begins, w.free)
	}
	e.codex.end("op", task.Completed, "done")
	e.status(id)
	asked := w.looks()
	// Ended: a result asks nothing, and so does a status that offers nothing.
	if out, err := call.Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"}); err != nil || out.Text != "done" || !out.Observed || w.looks() != asked {
		t.Fatal(out, err, w.looks())
	}
	e.rights.Control = false
	s, err := forCaller(e.Service, allowed).Status(ctx, StatusQuery{TaskID: id})
	if err != nil || !s.Observed || w.looks() != asked {
		t.Fatal(s, err, w.looks())
	}
	if _, err := forCaller(e.Service, allowed).Status(ctx, StatusQuery{TaskID: id, IncludeEvidence: true}); err != nil || w.looks() != asked+1 {
		t.Fatal(err, w.looks())
	}
	// A launch that may control asks no Codex for an ended row either.
	e.rights.Control = true
	if s, err := forCaller(e.Service, allowed).Status(ctx, StatusQuery{TaskID: id}); err != nil || !s.Observed || w.looks() != asked+1 {
		t.Fatal(s, err, w.looks())
	}
}

func TestWithoutACodexTheStoredRowAnswers(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.agents()
	w.missing = func(task.Binding) error { return &codexdomain.Failure{Code: codexdomain.DaemonUnavailable} }
	before := len(e.clients)
	s := e.status(id)
	if s.Observed || s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{}) || !s.MayNeedApproval || len(e.clients) != before {
		t.Fatal(s)
	}
	if out, err := forCaller(e.Service, allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"}); err != nil || out.Observed || out.Lifecycle != task.Running {
		t.Fatal(out, err)
	}
}

// The route takes every action, and only the run's right to control offers one.
func TestAStatusWithoutTheRightToControlOffersNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if s := e.status(id); !s.Capabilities.Message || !s.Capabilities.Cancel {
		t.Fatal(s)
	}
	e.rights.Control = false
	if s := e.status(id); !s.Observed || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
}

// Changes go over the saved route alone, so an agent's grant offers none, and
// what the route offers is admitted.
func TestEveryOfferedActionIsAdmittedOverTheSavedRoute(t *testing.T) {
	e := start(t)
	id := e.created("op")
	saved := e.grant
	ctx := context.Background()
	call := forCaller(e.Service, allowed)
	w := e.agents()
	offers := func(when string, want task.Capabilities) {
		t.Helper()
		if s := e.status(id); s.Capabilities != want {
			t.Fatal(when, s.Capabilities)
		}
	}
	// Observed over the agent's grant, which proves every action.
	offers("route absent", task.Capabilities{})
	if s := e.status(id); !s.Observed || w.looks() == 0 {
		t.Fatal(s, w.looks())
	}
	e.published = nil
	other := saved.Selection.(selection)
	other.binding.ProjectID = "another"
	e.grant.Selection = other
	offers("route of another project", task.Capabilities{})
	e.grant.Selection = saved.Selection

	e.grant.Capabilities = task.Capabilities{Message: true}
	offers("route that only steers", task.Capabilities{Message: true})
	if _, err := call.Stop(ctx, stopping(id, "op", "refused")); err != task.ErrUnsupported {
		t.Fatal("a stop that was not offered", err)
	}
	e.grant.Capabilities = saved.Capabilities

	offers("running", task.Capabilities{Message: true, Cancel: true})
	if _, err := call.Message(ctx, following(id, "op", "steer")); err != nil {
		t.Fatal("the offered message", err)
	}
	if _, err := call.Stop(ctx, stopping(id, "op", "stop")); err != nil {
		t.Fatal("the offered stop", err)
	}
	e.codex.end("op", task.Interrupted, "")
	e.status(id)
	offers("ended", task.Capabilities{Continue: true})
	if out, err := call.Continue(ctx, ContinueCommand(following(id, "op", "next"))); err != nil || out.Receipt.State != task.Known {
		t.Fatal("the offered continue", out, err)
	}
}

// The offers are asked after the evidence, so a route that goes during it offers
// nothing, and neither does a look that it spends: the rest of the time is kept to
// tell the stored row.
func TestOffersAreAskedAfterTheEvidence(t *testing.T) {
	for name, c := range map[string]struct {
		during func(*engine, context.CancelFunc)
		want   task.Capabilities
	}{
		"route withdrawn": {func(e *engine, _ context.CancelFunc) { e.published = task.ErrUnavailable }, task.Capabilities{}},
		"time spent":      {func(_ *engine, spend context.CancelFunc) { spend() }, task.Capabilities{}},
	} {
		e := start(t)
		id := e.created("op")
		e.codex.end("op", task.Completed, "done")
		e.status(id)
		e.codex.reported = &task.TurnEvidence{CommandCount: 1}
		_, over := e.shared()
		e.codex.reading = func() { c.during(e, *over) }
		out, err := forCaller(e.Service, allowed).Status(context.Background(), StatusQuery{TaskID: id, IncludeEvidence: true})
		if err != nil || out.Capabilities != c.want || len(e.codex.asked) != 1 {
			t.Fatal(name, out, err)
		}
	}
}

// A turn's own policy is not stored: only the saved route of the row, where it
// asks nobody, says that a running turn waits for nobody.
func TestMayNeedApprovalFollowsTheSavedRouteOfTheRow(t *testing.T) {
	e := start(t)
	id := e.created("op")
	saved := e.grant
	told := func(when string, mayAsk bool) *StatusResult {
		t.Helper()
		s := e.status(id)
		if s.Row.Lifecycle != task.Running || s.MayNeedApproval != mayAsk {
			t.Fatal(when, s.MayNeedApproval)
		}
		return s
	}
	told("route", true)
	e.grant.ApprovalPolicy = "never"
	told("route that asks nobody", false)
	_, over := e.shared()
	e.codex.seen = func() { (*over)() }
	for _, policy := range []string{"never", saved.ApprovalPolicy} {
		e.grant.ApprovalPolicy = policy
		if s := told("look that ran out "+policy, true); s.Observed || s.Capabilities != (task.Capabilities{}) {
			t.Fatal(s)
		}
	}
	e.codex.seen = nil
	// Agents that read every folder stand behind the route from here on.
	e.agents()
	e.published = nil
	other := saved.Selection.(selection)
	other.binding.Model = "another"
	e.grant.ApprovalPolicy, e.grant.Selection = "never", other
	told("route of another binding", true)
	e.published, e.grant.Selection = task.ErrUnavailable, saved.Selection
	told("route lost", true)
}

func TestTheSavedRouteIsAskedFirst(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.agents()
	e.published = nil
	if s := e.status(id); !s.Observed || !s.MayNeedApproval || w.looks() != 0 {
		t.Fatal(s, w.looks())
	}
}

// shared gives every look a context that the test ends, and keeps the time it
// was asked to end at.
func (e *engine) shared() (end *time.Time, over *context.CancelFunc) {
	end, over = new(time.Time), new(context.CancelFunc)
	e.within = func(ctx context.Context, at time.Time) (context.Context, context.CancelFunc) {
		looking, cancel := context.WithCancel(ctx)
		*end, *over = at, cancel
		return looking, cancel
	}
	return end, over
}

func TestAPreparationThatOutlivesItsShareGivesTheStoredRow(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.agents()
	w.slow = true
	// The share of the look is shortened, and what it was asked for is kept.
	var end time.Time
	e.within = func(ctx context.Context, at time.Time) (context.Context, context.CancelFunc) {
		end = at
		return context.WithTimeout(ctx, 50*time.Millisecond)
	}
	s := e.status(id)
	if w.outlived || s.Observed || s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{}) || !end.Equal(e.Now().Add(12*time.Second)) {
		t.Fatal(w.outlived, s, end)
	}
	if out, err := forCaller(e.Service, allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"}); err != nil || w.outlived || out.Observed || out.Lifecycle != task.Running {
		t.Fatal(out, err, w.outlived)
	}
}

// A saved route that is waited for takes only the share of the look: the stored
// row is told before the caller's own time is over.
func TestARouteThatIsWaitedForGivesTheStoredRow(t *testing.T) {
	for _, control := range []bool{true, false} {
		e := start(t)
		id := e.created("op")
		e.agents()
		e.d.Grants = stagedGrants(nil)
		e.rights.Control = control
		e.within = func(ctx context.Context, _ time.Time) (context.Context, context.CancelFunc) {
			return context.WithTimeout(ctx, 50*time.Millisecond)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		out, err := forCaller(e.Service, allowed).Status(ctx, StatusQuery{TaskID: id})
		if err != nil || ctx.Err() != nil || out.Row.Lifecycle != task.Running || out.Observed || out.Capabilities != (task.Capabilities{}) || !out.MayNeedApproval {
			t.Error(control, out, err, ctx.Err())
		}
		cancel()
	}
}

// Without the saved route nothing is offered, also where the agent's grant came in
// the time of the look.
func TestAGrantThatComesAfterTheLookOffersNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.agents()
	_, over := e.shared()
	w.missing = func(task.Binding) error {
		(*over)()
		return nil
	}
	if s := e.status(id); s.Observed || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
}

// What the look stored before its time was over is told.
func TestALookThatEndsBehindTheTurnstileAnswersTheRowAsStoredThen(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.codex.end("op", task.Completed, "done")
	e.agents()
	_, over := e.shared()
	e.codex.seen = func() { (*over)() }
	s := e.status(id)
	if s.Row.Lifecycle != task.Completed || !s.Observed || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
}

func TestACallerThatLeftDuringTheLookIsToldNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.agents()
	ctx, leave := context.WithCancel(context.Background())
	w.missing = func(task.Binding) error {
		leave()
		return task.ErrUnavailable
	}
	if out, err := forCaller(e.Service, allowed).Status(ctx, StatusQuery{TaskID: id}); out != nil || err != task.ErrUnavailable {
		t.Fatal(out, err)
	}
}

type due struct {
	context.Context
	at time.Time
}

func (d due) Deadline() (time.Time, bool) { return d.at, true }

func TestALookLeavesTheCallerTimeToAnswer(t *testing.T) {
	e := start(t)
	end, _ := e.shared()
	for given, want := range map[time.Duration]time.Duration{time.Minute: 12 * time.Second, 5 * time.Second: 3 * time.Second} {
		_, cancel := e.looking(due{context.Background(), e.Now().Add(given)})
		cancel()
		if !end.Equal(e.Now().Add(want)) {
			t.Fatal(given, *end)
		}
	}
}

func TestALaunchThatMayOnlySeeStartsNoServer(t *testing.T) {
	for rights, begin := range map[Rights]bool{{See: true}: false, {See: true, Create: true}: true, {See: true, Control: true}: true} {
		e := start(t)
		id := e.created("op")
		w := e.agents()
		e.rights = rights
		e.status(id)
		if !slices.Equal(w.begins, []bool{begin}) {
			t.Fatal(rights, w.begins)
		}
	}
}
