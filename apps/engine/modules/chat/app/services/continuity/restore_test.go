package continuity

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestRestoreAndDelete(t *testing.T) {
	store := newMemory()
	store.sessions[binding] = session.New(binding)
	f, deleted := &fences{}, []string{}
	tasks := stored{deleted: &deleted}
	c, err := NewContinuity(ContinuityDependencies{Owner: "owner", Profile: "profile", Store: store, Tasks: tasks, Fences: f, Engine: newEngine(), Gate: &sync.Mutex{}})
	if err != nil {
		t.Fatal(err)
	}
	restore := func(loaded bool) RestoreResult {
		t.Helper()
		result, err := c.Restore(context.Background(), RestoreCommand{Tasks: []string{binding.TaskID}, Loaded: loaded, ModelID: "farol/chatgpt"})
		if err != nil {
			t.Fatal(err)
		}
		return *result
	}
	got := restore(false)
	if len(got.Views) != 1 || got.Views[0].View.Phase != session.Active || len(got.Swept) != 0 || len(f.released) != 0 ||
		got.Fence.Status != FenceReconciled {
		t.Fatal(got, f.released)
	}
	// The reconciliation takes the fences of what was swept, after it raised.
	if got := restore(true); !slices.Equal(got.Swept, []string{"gone"}) || len(f.released) != 0 || len(f.reconciled) != 2 {
		t.Fatal(got, f.released, f.reconciled)
	}
	checkDelete(t, c, store, f, tasks, &deleted)
}

// ending is a store whose caller ends at its first read.
type ending struct {
	repo.ContextStore
	end func()
}

func (s ending) Load(ctx context.Context, b session.Binding) (session.Session, bool, error) {
	s.end()
	return s.ContextStore.Load(ctx, b)
}

// Whatever step it reached, a cut off start raises no sentinel and records
// nothing, as it concluded nothing.
func TestACutOffRestoreRecordsNothing(t *testing.T) {
	for _, during := range []string{"the reconciliation", "the reading"} {
		ctx, end := context.WithCancel(context.Background())
		f, written := &fences{}, &records{}
		var fenced client.ContextFences = f
		var store repo.ContextStore = newMemory()
		if during == "the reading" {
			store = ending{store, end}
		} else {
			fenced = cutting{f, end}
		}
		c, err := NewContinuity(ContinuityDependencies{Owner: "owner", Profile: "profile", Store: store, Tasks: stored{},
			Fences: fenced, Engine: newEngine(), Records: written, Clock: &outside{}, Gate: &sync.Mutex{}})
		if err != nil {
			t.Fatal(err)
		}
		got, err := c.Restore(ctx, RestoreCommand{Tasks: []string{"task"}, ModelID: "farol/chatgpt"})
		if got != nil || err != context.Canceled || len(f.raised) != 0 || written.count != 0 {
			t.Fatal(during, got, err, f.raised, written.count)
		}
	}
}

// cutting is a fence whose caller ends while it reconciles.
type cutting struct {
	client.ContextFences
	end func()
}

func (f cutting) Reconcile(ctx context.Context, _ []client.FencedSummary) error {
	f.end()
	return ctx.Err()
}

type records struct{ count int }

func (r *records) PutRecovery(context.Context, repo.Recovery) error {
	r.count++
	return nil
}

// disk is the durable state of the context store and the fence over one or more
// processes: each write changes what the next reads. after runs once a write is
// made; a panic in it ends the process there.
type disk struct {
	*traces
	stored
	directories []string
	raised      map[string]string // fenced operation to its task
	records     []repo.Recovery
	unfenced    bool
	unheld      bool
	unrecorded  bool
	after       func(step string)
}

func (d *disk) Attempts(_ context.Context, b session.Binding) ([]session.Attempt, error) {
	var kept []session.Attempt
	for _, attempt := range d.traces.attempts {
		if attempt.Binding == b {
			kept = append(kept, attempt)
		}
	}
	slices.SortFunc(kept, func(x, y session.Attempt) int { return cmp.Compare(x.OperationID, y.OperationID) })
	return kept, d.attemptsErr
}

func (d *disk) DeleteAttempt(ctx context.Context, b session.Binding, op string) error {
	if err := d.traces.DeleteAttempt(ctx, b, op); err != nil {
		return err
	}
	d.after("the attempt deleted")
	return nil
}

func (d *disk) Sweep(_ context.Context, _ session.Inventory, bindingFor func(string) session.Binding) (session.Swept, error) {
	if d.sweepErr != nil {
		return session.Swept{}, d.sweepErr
	}
	var swept session.Swept
	d.directories = slices.DeleteFunc(d.directories, func(task string) bool {
		if task != "gone" {
			return false
		}
		swept.Deleted = append(swept.Deleted, bindingFor(task).TaskID)
		return true
	})
	d.after("the sweep")
	return swept, nil
}

func (d *disk) Raise(_ context.Context, op, task string) error {
	if d.unheld {
		return failed
	}
	d.raised[op] = task
	return nil
}

func (d *disk) Lower(_ context.Context, op string) error {
	delete(d.raised, op)
	d.after("the fence lowered")
	return nil
}

func (d *disk) Release(_ context.Context, task string) error {
	maps.DeleteFunc(d.raised, func(_, of string) bool { return of == task })
	d.after("the release")
	return nil
}

func (d *disk) Standing(context.Context) (bool, error) { return len(d.raised) > 0, nil }

func (d *disk) Reconcile(_ context.Context, open []client.FencedSummary) error {
	if d.unfenced {
		return failed
	}
	for _, one := range open {
		d.raised[one.OperationID] = one.TaskID
	}
	d.after("the missing raised")
	maps.DeleteFunc(d.raised, func(op, _ string) bool {
		return !slices.ContainsFunc(open, func(one client.FencedSummary) bool { return one.OperationID == op })
	})
	d.after("the fence reconciled")
	return nil
}

func (d *disk) PutRecovery(_ context.Context, recovery repo.Recovery) error {
	if d.unrecorded {
		return failed
	}
	d.records = append(d.records, recovery)
	d.after("the record")
	return nil
}

// A process that fails or ends at any step of a start leaves a state from which
// the next start concludes the same, and says so.
func TestRestoreAfterARestartAtAnyStep(t *testing.T) {
	type world struct {
		disk  *disk
		store *memory
	}
	concluded := "CHECKPOINT_CONTENT_INVALID"
	unreadable := RecoverResult{Status: FenceKept, Code: storeUnreadable}
	done := RecoverResult{Status: FenceReconciled, Unresolved: 1}
	cases := map[string]struct {
		cut   func(*world)
		first RecoverResult
	}{
		"the sweep fails":    {func(w *world) { w.disk.sweepErr = failed }, done},
		"the tasks fail":     {func(w *world) { w.disk.tasksErr = failed }, unreadable},
		"the attempts fail":  {func(w *world) { w.disk.attemptsErr = failed }, unreadable},
		"the session fails":  {func(w *world) { w.store.fail = "load" }, unreadable},
		"the deletion fails": {func(w *world) { w.disk.fail = "deleteAttempt" }, RecoverResult{Status: FenceReconciled, Unresolved: 2}},
		"the fence fails": {func(w *world) { w.disk.unfenced = true },
			RecoverResult{Status: FenceKept, Code: fenceUnreconciled, Held: true}},
		"no fence at all": {func(w *world) { w.disk.unfenced, w.disk.unheld = true, true },
			RecoverResult{Status: FenceKept, Code: fenceUnreconciled}},
		"the record fails": {func(w *world) { w.disk.unrecorded = true }, done},
	}
	// The durable steps of a start, after each of which the process ends.
	for _, step := range []string{"the sweep", "the attempt deleted", "the missing raised", "the fence reconciled", "the record"} {
		cases["ends after "+step] = struct {
			cut   func(*world)
			first RecoverResult
		}{cut: func(w *world) {
			w.disk.after = func(made string) {
				if made == step {
					panic(step)
				}
			}
		}}
	}
	// Every fence stands, or the only one is of a task that is gone.
	standing := map[string]map[string]string{
		"all":        {"sent": binding.TaskID, "unknown": binding.TaskID, "closed": "gone"},
		"the orphan": {"closed": "gone"},
	}
	for name, c := range cases {
		for which, raised := range standing {
			t.Run(name+" over "+which, func(t *testing.T) {
				attempt := func(op string, phase session.Progress) session.Attempt {
					return session.Attempt{OperationID: op, Binding: binding, Phase: phase}
				}
				w := &world{store: newMemory(), disk: &disk{
					traces: &traces{attempts: map[string]session.Attempt{
						"sent": attempt("sent", session.PossibleSend), "unknown": attempt("unknown", session.SentUnknown),
					}},
					stored:      stored{tasks: []session.TaskBinding{{Readable: true, Binding: binding}}},
					directories: []string{binding.TaskID, "gone"},
					raised:      maps.Clone(raised),
					after:       func(string) {},
				}}
				current := session.New(binding)
				current.Phase, current.BlockedCode = session.Blocked, &concluded
				current.Operation = &session.Operation{Request: session.Request{OperationID: "sent"}}
				w.store.sessions[binding] = current
				// restore is one process; ended says it did not return.
				restore := func() (fence RecoverResult, ended bool) {
					t.Helper()
					fences := HoldFences(w.disk)
					engine := NewSummaryTurns(SummaryDependencies{Traces: w.disk, Fence: fences})
					continuity, err := NewContinuity(ContinuityDependencies{Owner: "owner", Profile: "profile", Store: w.store,
						Tasks: w.disk, Fences: fences, Engine: engine, Records: w.disk, Clock: &outside{}, Gate: &sync.Mutex{}})
					if err != nil {
						t.Fatal(err)
					}
					defer func() {
						if recover() != nil {
							ended = true
						}
					}()
					recovery := New(fences, continuity)
					if _, err := recovery.Run(context.Background(), RunCommand{Loaded: true}); err != nil {
						t.Fatal(err)
					}
					return *fenceOf(recovery), false
				}
				c.cut(w)
				dies := c.first == RecoverResult{}
				if got, ended := restore(); ended != dies || got != c.first {
					t.Fatal(got, ended)
				}
				if c.first == unreadable && !maps.Equal(w.disk.raised, raised) {
					t.Fatal("a store that cannot be read lowers nothing", w.disk.raised)
				}

				// The next process finds what was left and nothing fails.
				w.disk.sweepErr, w.disk.tasksErr, w.disk.attemptsErr, w.store.fail, w.disk.fail = nil, nil, nil, "", ""
				w.disk.unfenced, w.disk.unheld, w.disk.unrecorded = false, false, false
				w.disk.after = func(string) {}
				if got, _ := restore(); got != done {
					t.Fatal(got)
				}
				last := w.disk.records[len(w.disk.records)-1]
				if !maps.Equal(w.disk.raised, map[string]string{"unknown": binding.TaskID}) ||
					!slices.Equal(slices.Collect(maps.Keys(w.disk.traces.attempts)), []string{"unknown"}) ||
					!slices.Equal(w.disk.directories, []string{binding.TaskID}) ||
					last.Status != "reconciled" || *last.Unresolved != 1 || last.Held != nil || last.Code != "" {
					t.Fatal(w.disk.raised, w.disk.traces.attempts, w.disk.directories, last)
				}
			})
		}
	}
}

func TestViews(t *testing.T) {
	store := newMemory()
	if view, found := shown(context.Background(), store, binding); found {
		t.Fatal(view)
	}
	s := session.New(binding)
	s.Phase, s.BlockedCode = session.OutcomeUnknown, ptr("SUMMARY_SUBMISSION_UNRESOLVED")
	s.LastCompletedRequest = &session.Request{Source: session.CanonicalHistory}
	store.sessions[binding] = s
	want := View{Epoch: s.Epoch, Phase: session.OutcomeUnknown, Source: session.CanonicalHistory, Code: "SUMMARY_SUBMISSION_UNRESOLVED"}
	if view, found := shown(context.Background(), store, binding); !found || view != want {
		t.Fatal(view)
	}
	s.Phase = session.Active
	if view := viewOf(s); view.Code != "" {
		t.Fatal("an active session shows no code", view)
	}
	for text, code := range map[string]string{
		"CONTEXT_SESSION_CORRUPT": "CONTEXT_SESSION_CORRUPT", "open x: denied": stateUnreadable,
	} {
		view, found := shown(context.Background(), broken{store, errors.New(text)}, binding)
		if !found || view != (View{Epoch: 1, Phase: session.Blocked, Code: code}) {
			t.Fatal(view)
		}
	}
}

// broken is a store that cannot be read.
type broken struct {
	*memory
	err error
}

func (b broken) Load(context.Context, session.Binding) (session.Session, bool, error) {
	return session.Session{}, false, b.err
}
