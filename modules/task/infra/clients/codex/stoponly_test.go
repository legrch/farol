package codex

// A selection that only stops, over the controlled pipe. No account, native
// host, installed tool or live provider is qualified.
import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/task/domain/task"
)

// newStopOnlyFixture is a client of such a selection over a turn in status.
func newStopOnlyFixture(t *testing.T, status *string) (*Client, *pipeFixture) {
	t.Helper()
	s := testSelection()
	s.StopOnly = true
	f := &pipeFixture{selection: s}
	f.valid.Store(true)
	f.handle = func(q fixtureRequest) (any, bool) {
		v, drop := cancelResponse(f, q)
		if q.method == "thread/turns/list" {
			v.(map[string]any)["data"].([]any)[0].(map[string]any)["status"] = *status
		}
		return v, drop
	}
	c, err := New(Options{Selection: s, Interrupt: interruptQualification(s), Boundary: f, Now: func() time.Time { return s.GrantedAt.Add(time.Minute) }, Recheck: func(context.Context, task.Binding) error { return nil }, RecheckDispatch: fixtureDispatchCheck})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c, f
}

func TestSourceOnlyAStopOnlySelectionTakesNoProofThatStartsATurn(t *testing.T) {
	s := testSelection()
	s.StopOnly = true
	for name, mutate := range map[string]func(*Options){
		"follow-up": func(o *Options) { o.Followup = followupQualification(s) },
		"message":   func(o *Options) { o.Message = messageQualification(s) },
	} {
		o := Options{Selection: s, Boundary: &pipeFixture{selection: s}, Now: time.Now, Recheck: func(context.Context, task.Binding) error { return nil }}
		mutate(&o)
		if c, err := New(o); c != nil || !errors.Is(err, task.ErrInvalid) {
			t.Fatal(name, c, err)
		}
	}
}

func TestSourceOnlyAStopOnlySelectionStartsSteersAndReadsNothing(t *testing.T) {
	ctx := context.Background()
	status := "completed"
	c, f := newStopOnlyFixture(t, &status)
	caps, err := c.Supports(ctx, c.selection.Binding)
	if err != nil || caps != (task.Capabilities{Cancel: true}) {
		t.Fatal(caps, err)
	}
	progress := func(task.Reference) error { t.Error("unstarted lineage"); return nil }
	if r, _ := c.Create(ctx, dispatch(c.selection, "create"), progress); r.State != task.Rejected {
		t.Fatal("create", r)
	}
	if r, _ := c.Continue(ctx, followupDispatch(c.selection, "continue"), progress); r.State != task.Rejected {
		t.Fatal("continue", r)
	}
	if r, err := c.Message(ctx, messageDispatch(c.selection, "steer"), progress); r.State != task.Rejected || !errors.Is(err, task.ErrUnsupported) {
		t.Fatal("message", r, err)
	}
	// Where a turn stands is told, but not what it answered.
	if seen, err := c.Observe(ctx, c.selection.Binding, completeRef()); !errors.Is(err, task.ErrUnknown) || seen.Result != "" {
		t.Fatal("a final answer was read", seen, err)
	}
	if got, err := c.Evidence(ctx, c.selection.Binding, completeRef()); err == nil {
		t.Fatal("evidence was read", got)
	}
	if turn, found, err := c.NewTurn(ctx, c.selection.Binding, completeRef(), "lost"); found || err == nil {
		t.Fatal("a transcript was searched", turn)
	}
	// The wire itself takes none of the four, whoever asks the connection.
	for _, method := range []string{"thread/start", "turn/start", "turn/steer", "thread/items/list"} {
		if _, err := c.connection.requestChecked(ctx, method, map[string]any{}, func() error { return nil }); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal(method, err)
		}
		if len(f.seen(method)) != 0 {
			t.Fatal("sent", method)
		}
	}
	status = "inProgress"
	if seen, err := c.Observe(ctx, c.selection.Binding, completeRef()); err != nil || seen.Lifecycle != task.Running || seen.Result != "" {
		t.Fatal(seen, err)
	}
	r, err := c.Cancel(ctx, cancelDispatch(c.selection, "stop"), func(task.Reference) error { return nil })
	if err != nil || r.State != task.Known || !r.CancelRequested || len(f.seen("turn/interrupt")) != 1 || f.launches.Load() != 1 {
		t.Fatal(r, err)
	}
	status = "interrupted"
	if seen, err := c.Observe(ctx, c.selection.Binding, completeRef()); err != nil || seen.Lifecycle != task.Interrupted {
		t.Fatal(seen, err)
	}
}

// The turn of another binding is refused by the client as under any selection.
func TestSourceOnlyAStopOnlySelectionReachesItsBindingAlone(t *testing.T) {
	status := "inProgress"
	c, f := newStopOnlyFixture(t, &status)
	for name, change := range map[string]func(*task.Binding){
		"writer": func(b *task.Binding) { b.Writer.Path = "/fixture/other" },
		"model":  func(b *task.Binding) { b.Model = "other" },
		"host":   func(b *task.Binding) { b.HostID = "other" },
	} {
		d := cancelDispatch(c.selection, "stop-"+strings.ReplaceAll(name, " ", "-"))
		change(&d.Intent.Binding)
		r, _ := c.Cancel(context.Background(), d, func(task.Reference) error { return nil })
		if r.State != task.Rejected || len(f.seen("turn/interrupt")) != 0 {
			t.Fatal(name, r)
		}
		if _, err := c.Observe(context.Background(), d.Intent.Binding, completeRef()); !errors.Is(err, task.ErrIdentity) {
			t.Fatal(name, err)
		}
	}
}
