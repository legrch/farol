package continuity

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

func TestARecoveryRestoresOnceAndKeepsWhatItConcluded(t *testing.T) {
	// Records that cannot be listed count as standing.
	for name, up := range map[string]*fences{
		"standing": {
			standing: true,
			fail:     true,
		},
		"unlisted": {
			unlisted: failed,
			fail:     true,
		},
	} {
		store, bound := newMemory(), session.StoredBinding("task")
		store.sessions[bound] = session.New(bound)
		var swept []session.Inventory
		var asked []session.Binding
		r := launch(Deps{
			Store: store,
			Tasks: stored{
				swept: &swept,
				bound: &asked,
			},
			Fences: up,
		})
		first, err := r.Recover(context.Background(), capabilityport.RecoverContextParams{
			Tasks:  []string{"task"},
			Loaded: true,
		})
		shows := map[string]conversation.ContextSummary{"task": {
			Presence: conversation.Reported,
			Epoch:    1,
			Phase:    session.Active,
		}}
		if err != nil || !first.Restored || !reflect.DeepEqual(first.Shown, shows) {
			t.Fatal(name, first, err)
		}
		second, err := r.Recover(context.Background(), capabilityport.RecoverContextParams{
			Tasks:  nil,
			Loaded: false,
		})
		if err != nil || second.Restored {
			t.Fatal(name, second, err)
		}
		// The values an earlier version bound the contexts to.
		if !reflect.DeepEqual(swept, []session.Inventory{{Loaded: true, Tasks: []string{"task"}}}) ||
			!reflect.DeepEqual(asked, []session.Binding{bound}) ||
			*fenceOf(r) != (session.Fence{
				Status: session.FenceKept,
				Code:   fenceUnreconciled,
				Held:   true,
			}) {
			t.Fatal(name, swept, asked, fenceOf(r))
		}
	}
}

func TestACutOffRecoveryConcludesNothing(t *testing.T) {
	ctx, cut := context.WithCancel(context.Background())
	var swept []session.Inventory
	r := launch(Deps{
		Tasks:  stored{swept: &swept},
		Fences: cutting{&fences{standing: true}, cut},
	})
	for range 2 {
		if got, err := r.Recover(ctx, capabilityport.RecoverContextParams{
			Tasks:  nil,
			Loaded: false,
		}); got.Restored || got.Shown != nil || !errors.Is(err, context.Canceled) {
			t.Fatal(got, err)
		}
	}
	if len(swept) != 1 || fenceOf(r) != nil {
		t.Fatal(swept, fenceOf(r))
	}
}

func TestARecoveryCutOffWhileTheRecordsAreListedConcludesNothing(t *testing.T) {
	ctx, cut := context.WithCancel(context.Background())
	records := &fences{during: cut}
	var swept []session.Inventory
	r := launch(Deps{
		Tasks:  stored{swept: &swept},
		Fences: records,
	})
	if got, err := r.Recover(ctx, capabilityport.RecoverContextParams{
		Tasks:  nil,
		Loaded: false,
	}); got.Restored || got.Shown != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(got, err)
	}
	select {
	case <-r.concluded:
		t.Fatal("concluded")
	default:
	}
	if r.lower(context.Background(), "operation"); len(records.lowered) != 0 {
		t.Fatal(records.lowered)
	}
	records.during, records.standing = nil, true
	got, err := r.Recover(context.Background(), capabilityport.RecoverContextParams{
		Tasks:  nil,
		Loaded: false,
	})
	if err != nil || !got.Restored || len(swept) != 1 || *fenceOf(r) != (session.Fence{Status: session.FenceReconciled}) {
		t.Fatal(got, err, swept, fenceOf(r))
	}
}

func TestTabsShowRecoveredContextsAndForgetClosedOnes(t *testing.T) {
	store, code := newMemory(), "D"
	recovered, fresh := session.StoredBinding("task"), session.StoredBinding("fresh")
	done := session.Request{
		OperationID:    "done",
		Source:         session.RetainedAgent,
		SourceBoundary: "boundary",
	}
	store.sessions[recovered] = retained.Stored(session.New(recovered),
		codec.Member{
			Name:  "epoch",
			Value: 2.0,
		}, codec.Member{
			Name:  "phase",
			Value: string(session.Blocked),
		}, codec.Member{
			Name:  "blockedCode",
			Value: code,
		},
		codec.Member{
			Name:  "lastCompletedOperationId",
			Value: done.OperationID,
		}, codec.Member{
			Name:  "lastCompletedRequest",
			Value: done.Value(),
		})
	store.sessions[fresh] = session.New(fresh)
	var swept []session.Inventory
	var deleted []string
	tabs := launch(Deps{
		Store: store,
		Tasks: stored{
			swept:   &swept,
			deleted: &deleted,
		},
		Fences: &fences{standing: true},
	})
	got, err := tabs.Recover(context.Background(), capabilityport.RecoverContextParams{
		Tasks:  []string{"task", "fresh"},
		Loaded: true,
	})
	want := map[string]conversation.ContextSummary{
		"task": {
			Presence: conversation.Reported,
			Epoch:    2,
			Phase:    session.Blocked,
			Source:   session.RetainedAgent,
			Code:     "D",
		},
		"fresh": {Presence: conversation.Reported, Epoch: 1, Phase: session.Active},
	}
	if err != nil || !got.Restored || !reflect.DeepEqual(got.Shown, want) || len(swept) != 1 || !swept[0].Loaded || !reflect.DeepEqual(swept[0].Tasks, []string{"task", "fresh"}) {
		t.Fatal(got, swept, err)
	}
	if err := tabs.Delete(context.Background(), "task"); err != nil || !slices.Equal(deleted, []string{"task"}) {
		t.Fatal(deleted, err)
	}
}

func TestRestoreAndDelete(t *testing.T) {
	store := newMemory()
	store.sessions[binding] = session.New(binding)
	f, deleted, gone := &fences{}, []string{}, []string{}
	tasks := stored{
		deleted: &deleted,
		gone:    &gone,
	}
	c := launch(Deps{
		Store:  store,
		Tasks:  tasks,
		Fences: f,
	})
	c.follow = true // as after a recovery
	restore := func(loaded bool) (map[string]conversation.ContextSummary, session.Fence) {
		t.Helper()
		shows, fence, err := c.restore(context.Background(), []string{binding.TaskID}, loaded)
		if err != nil {
			t.Fatal(err)
		}
		return shows, fence
	}
	shows, fence := restore(false)
	if len(shows) != 1 || shows[binding.TaskID].Phase != session.Active || len(gone) != 0 || len(f.released) != 0 ||
		fence.Status != session.FenceReconciled {
		t.Fatal(shows, fence, f.released)
	}
	// The reconciliation takes the fences of what was swept, after it raised.
	if restore(true); !slices.Equal(gone, []string{"gone"}) || len(f.released) != 0 || len(f.reconciled) != 2 {
		t.Fatal(gone, f.released, f.reconciled)
	}
	checkDelete(t, c, store, f, tasks, &deleted)
}

// ending is a store whose caller ends at its first read.
type ending struct {
	repoport.ContextStore
	end func()
}

func (s ending) FindSession(ctx context.Context, b session.Binding) (*session.Session, error) {
	s.end()
	return s.ContextStore.FindSession(ctx, b)
}

// Whatever step it reached, a cut off start raises no sentinel and records
// nothing, as it concluded nothing.
func TestACutOffRestoreRecordsNothing(t *testing.T) {
	for _, during := range []string{"the reconciliation", "the reading"} {
		ctx, end := context.WithCancel(context.Background())
		f, written := &fences{}, &records{}
		var fenced clientport.ContextFences = f
		var store repoport.ContextStore = newMemory()
		if during == "the reading" {
			store = ending{store, end}
		} else {
			fenced = cutting{f, end}
		}
		c := launch(Deps{
			Store:   store,
			Fences:  fenced,
			Records: written,
		})
		got, fence, err := c.restore(ctx, []string{"task"}, false)
		if got != nil || fence != (session.Fence{}) || err != context.Canceled || len(f.raised) != 0 || written.count != 0 {
			t.Fatal(during, got, err, f.raised, written.count)
		}
	}
}

// cutting is a fence whose caller ends while it reconciles.
type cutting struct {
	clientport.ContextFences
	end func()
}

func (f cutting) Reconcile(ctx context.Context, _ []clientport.FencedSummary) error {
	f.end()
	return ctx.Err()
}

// disk is the durable state of the context store and the fence over one or more
// processes: each write changes what the next reads. after runs once a write is
// made; a panic in it ends the process there.
type disk struct {
	*traces
	stored
	directories []string
	raised      map[string]string // fenced operation to its task
	records     []repoport.Recovery
	unfenced    bool
	unheld      bool
	unrecorded  bool
	after       func(step string)
}

func (d *disk) ListAttempts(_ context.Context, b session.Binding) ([]session.Attempt, error) {
	var kept []session.Attempt
	for _, attempt := range d.traces.attempts {
		if attempt.Binding == b {
			kept = append(kept, attempt)
		}
	}
	slices.SortFunc(kept, func(x, y session.Attempt) int { return cmp.Compare(x.OperationID, y.OperationID) })
	return kept, d.attemptsErr
}

func (d *disk) DeleteAttempt(ctx context.Context, p repoport.TraceParams) error {
	if err := d.traces.DeleteAttempt(ctx, p); err != nil {
		return err
	}
	d.after("the attempt deleted")
	return nil
}

func (d *disk) SweepTasks(_ context.Context, params repoport.SweepTasksParams) (session.Swept, error) {
	if d.sweepErr != nil {
		return session.Swept{}, d.sweepErr
	}
	var swept session.Swept
	d.directories = slices.DeleteFunc(d.directories, func(task string) bool {
		if task != "gone" {
			return false
		}
		swept.Deleted = append(swept.Deleted, params.BindingFor(task).TaskID)
		return true
	})
	d.after("the sweep")
	return swept, nil
}

func (d *disk) Raise(_ context.Context, params clientport.RaiseParams) error {
	if d.unheld {
		return failed
	}
	d.raised[params.OperationID] = params.TaskID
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

func (d *disk) Reconcile(_ context.Context, open []clientport.FencedSummary) error {
	if d.unfenced {
		return failed
	}
	for _, one := range open {
		d.raised[one.OperationID] = one.TaskID
	}
	d.after("the missing raised")
	maps.DeleteFunc(d.raised, func(op, _ string) bool {
		return !slices.ContainsFunc(open, func(one clientport.FencedSummary) bool { return one.OperationID == op })
	})
	d.after("the fence reconciled")
	return nil
}

func (d *disk) PutRecovery(_ context.Context, recovery repoport.Recovery) error {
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
	unreadable := session.Fence{
		Status: session.FenceKept,
		Code:   storeUnreadable,
	}
	done := session.Fence{
		Status:     session.FenceReconciled,
		Unresolved: 1,
	}
	cases := map[string]struct {
		cut   func(*world)
		first session.Fence
	}{
		"the sweep fails":   {func(w *world) { w.disk.sweepErr = failed }, done},
		"the tasks fail":    {func(w *world) { w.disk.tasksErr = failed }, unreadable},
		"the attempts fail": {func(w *world) { w.disk.attemptsErr = failed }, unreadable},
		"the session fails": {func(w *world) { w.store.fail = "load" }, unreadable},
		"the deletion fails": {func(w *world) { w.disk.fail = "deleteAttempt" }, session.Fence{
			Status:     session.FenceReconciled,
			Unresolved: 2,
		}},
		"the fence fails": {func(w *world) { w.disk.unfenced = true },
			session.Fence{
				Status: session.FenceKept,
				Code:   fenceUnreconciled,
				Held:   true,
			}},
		"no fence at all": {func(w *world) { w.disk.unfenced, w.disk.unheld = true, true },
			session.Fence{
				Status: session.FenceKept,
				Code:   fenceUnreconciled,
			}},
		"the record fails": {func(w *world) { w.disk.unrecorded = true }, done},
	}
	// The durable steps of a start, after each of which the process ends.
	for _, step := range []string{"the sweep", "the attempt deleted", "the missing raised", "the fence reconciled", "the record"} {
		cases["ends after "+step] = struct {
			cut   func(*world)
			first session.Fence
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
					return session.Attempt{
						OperationID: op,
						Binding:     binding,
						Phase:       phase,
					}
				}
				w := &world{
					store: newMemory(),
					disk: &disk{
						traces: &traces{attempts: map[string]session.Attempt{
							"sent":    attempt("sent", session.PossibleSend),
							"unknown": attempt("unknown", session.SentUnknown),
						}},
						stored:      stored{tasks: []session.TaskBinding{{Readable: true, Binding: binding}}},
						directories: []string{binding.TaskID, "gone"},
						raised:      maps.Clone(raised),
						after:       func(string) {},
					},
				}
				current, err := retained.Begun(session.New(binding), session.Request{
					OperationID:    "sent",
					Source:         session.RetainedAgent,
					SourceBoundary: "boundary",
				}).
					BlockContext(concluded)
				if err != nil {
					t.Fatal(err)
				}
				w.store.sessions[binding] = current
				// restore is one process; ended says it did not return.
				restore := func() (fence session.Fence, ended bool) {
					t.Helper()
					recovery := New(Deps{
						Store:   w.store,
						Tasks:   w.disk,
						Traces:  w.disk,
						Fences:  w.disk,
						Records: w.disk,
						Clock:   &outside{},
						IDs:     &outside{},
					})
					defer func() {
						if recover() != nil {
							ended = true
						}
					}()
					if _, err := recovery.Recover(context.Background(), capabilityport.RecoverContextParams{
						Tasks:  nil,
						Loaded: true,
					}); err != nil {
						t.Fatal(err)
					}
					return *fenceOf(recovery), false
				}
				c.cut(w)
				dies := c.first == session.Fence{}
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

func TestAStoreThatCannotBeReadIsShownAsBlocked(t *testing.T) {
	store := newMemory()
	if view, found := shown(context.Background(), store, binding); found {
		t.Fatal(view)
	}
	store.sessions[binding] = session.New(binding)
	if view, found := shown(context.Background(), store, binding); !found || view != store.sessions[binding].View() {
		t.Fatal(view)
	}
	view, found := shown(context.Background(), broken{store, errors.New("CONTEXT_SESSION_CORRUPT")}, binding)
	if !found || view != session.Unreadable("CONTEXT_SESSION_CORRUPT") {
		t.Fatal(view)
	}
}

// broken is a store that cannot be read.
type broken struct {
	*memory
	err error
}

func (b broken) FindSession(context.Context, session.Binding) (*session.Session, error) {
	return nil, b.err
}
