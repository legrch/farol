package registry

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

func TestAdmitMakesTheIdentitiesItDoesNotHave(t *testing.T) {
	w := opened(t)
	owner := must[*AdmitResult](t)(w.s.Admit(background, AdmitCommand{Origin: FromOwner, Thread: "ignored"}))
	if task := owner.Task; owner.Revision != 1 || task.ID != "id-1" || task.SessionID != "id-2" || task.TurnID != "id-3" ||
		task.Label != "ChatGPT task 1" || task.Lifecycle != registry.Idle {
		t.Fatalf("%+v %+v", owner.Revision, task)
	}
	thread := must[*AdmitResult](t)(w.s.Admit(background, AdmitCommand{Origin: FromThread, Thread: "thread-1", Epoch: 1}))
	if task := thread.Task; thread.Revision != 2 || task.ID != "thread-1" || task.SessionID != "thread-1" || task.TurnID != "id-6" ||
		task.Label != "Codex task 1" || task.Lifecycle != registry.Running || task.TurnInFlight {
		t.Fatalf("%+v %+v", thread.Revision, task)
	}
	_, err := w.s.Admit(background, AdmitCommand{Origin: FromThread, Thread: "thread-1", Epoch: 1})
	refused(t, err, registry.ErrDuplicate)
	_, err = w.s.Admit(background, AdmitCommand{Origin: "other"})
	refused(t, err, registry.ErrValue)
	// A thread's admission starts a turn, which needs an epoch.
	_, err = w.s.Admit(background, AdmitCommand{Origin: FromThread, Thread: "thread-2"})
	refused(t, err, registry.ErrValue)
	_, err = w.s.Admit(background, AdmitCommand{Origin: FromThread, Epoch: 1})
	refused(t, err, ErrIdentity)
	w.ids.failure = errors.New("no entropy")
	_, err = w.s.Admit(background, AdmitCommand{Origin: FromOwner})
	refused(t, err, ErrUnavailable)
	if w.read().Revision != 2 || w.disk.saves != 2 || w.lease.holding() {
		t.Fatal(w.read().Revision, w.disk.saves, w.lease.holding())
	}
}

func TestConcurrentAdmissionsStopAtTheLimit(t *testing.T) {
	w := opened(t)
	// Every save runs under the lease, one at a time, and takes long enough that
	// the other admissions arrive during it.
	w.disk.during = func() {
		time.Sleep(2 * time.Millisecond)
		if !w.lease.holding() {
			t.Error("saved without the lease")
		}
	}
	const asked = 12
	var group sync.WaitGroup
	results := make([]*AdmitResult, asked)
	failures := make([]error, asked)
	for i := range asked {
		group.Add(1)
		go func() {
			defer group.Done()
			results[i], failures[i] = w.s.Admit(background, AdmitCommand{Origin: FromOwner})
		}()
	}
	group.Wait()
	var revisions []uint64
	for i := range asked {
		if failures[i] == nil {
			revisions = append(revisions, results[i].Revision)
		} else if !errors.Is(failures[i], registry.ErrCapacity) {
			t.Fatal(failures[i])
		}
	}
	slices.Sort(revisions)
	if !slices.Equal(revisions, []uint64{1, 2, 3, 4, 5}) || len(w.disk.held().Tasks) != 5 || w.lease.count != asked {
		t.Fatal(revisions, len(w.disk.held().Tasks), w.lease.count)
	}
}

func TestABusyLeaseRefusesNewWorkAndWritesNothing(t *testing.T) {
	w := opened(t)
	w.thread("t")
	saves := w.disk.saves
	calls := map[string]func() error{
		"admit": func() error { _, err := w.s.Admit(background, AdmitCommand{Origin: FromOwner}); return err },
		"begin": func() error {
			_, err := w.s.Begin(background, BeginCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 1})
			return err
		},
		// A turn on a task that already runs writes nothing and still asks.
		"begin again": func() error {
			_, err := w.s.Begin(background, BeginCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 2})
			return err
		},
		"agent start": func() error {
			_, err := w.s.Observe(background, ObserveCommand{ID: "t", TurnID: w.turnOf("t"), AgentStart: agent(registry.AgentRunning)})
			return err
		},
	}
	w.lease.busy = true
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrExcluded) {
			t.Fatal(name, err)
		}
	}
	w.lease.busy, w.lease.failure = false, errors.New("unsafe")
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrUnavailable) {
			t.Fatal(name, err)
		}
	}
	if w.disk.saves != saves || w.read().Revision != 1 {
		t.Fatal(w.disk.saves, w.read().Revision)
	}
	// Every other change takes no lease.
	w.lifecycle("t", registry.Running)
	w.settle("t", 1, registry.TurnCompleted)
	w.lifecycle("t", registry.Idle)
}

func TestALeaseLostBeforeTheRenameRefusesAsABusyOne(t *testing.T) {
	w := opened(t)
	w.lease.lost = true
	_, err := w.s.Admit(background, AdmitCommand{Origin: FromOwner})
	refused(t, err, ErrExcluded)
	if state := w.read(); state.Revision != 0 || len(state.Tasks) != 0 || w.disk.found || w.lease.holding() {
		t.Fatalf("%+v %v %v", state, w.disk.found, w.lease.holding())
	}
	w.lease.lost = false
	w.thread("t")
}

func TestAReleaseThatFailsAfterTheSaveIsOnlyLogged(t *testing.T) {
	w := opened(t)
	w.lease.released = errors.New("disk")
	w.thread("t")
	if len(w.disk.held().Tasks) != 1 || w.read().Revision != 1 || !slices.Equal(w.log.all, []string{"live task lease release failed"}) {
		t.Fatal(w.log.all, w.read().Revision)
	}
}

func TestAdmitRefusesAnIdentityItCannotCarry(t *testing.T) {
	w := opened(t)
	for _, thread := range []string{"a\xed\xa0\x80", "a\xed\xb0\x80", strings.Repeat("a", 500)} {
		_, err := w.s.Admit(background, AdmitCommand{Origin: FromThread, Thread: thread, Epoch: 1})
		refused(t, err, ErrIdentity)
	}
	if w.disk.saves != 0 || len(w.read().Tasks) != 0 {
		t.Fatal(w.disk.saves, w.read().Tasks)
	}
}

// A thread's admission leaves its turn open, so Launch needs nothing between.
func TestAThreadsAdmissionOpensItsTurn(t *testing.T) {
	w := opened(t)
	admitted := must[*AdmitResult](t)(w.s.Admit(background, AdmitCommand{Origin: FromThread, Thread: "t", Epoch: 7}))
	id := admitted.Task.TurnID
	_, err := w.s.Launch(background, LaunchCommand{ID: "t", TurnID: id, Epoch: 1})
	refused(t, err, registry.ErrStale)
	launched := must[*LaunchResult](t)(w.s.Launch(background, LaunchCommand{ID: "t", TurnID: id, Epoch: 7}))
	// One save for the admission with its turn, one for the launch.
	if !launched.Task.TurnInFlight || w.disk.saves != 2 {
		t.Fatalf("%+v %d", launched.Task, w.disk.saves)
	}
}

// The identity of a task does not name its admission: a thread can be closed
// and admitted again, with a page whose epochs start over, and whatever was
// still on its way for the closed one finds nothing to write.
func TestACommandOfAClosedAdmissionWritesNothing(t *testing.T) {
	w := opened(t)
	w.thread("t")
	old := w.turnOf("t")
	must[*RemoveResult](t)(w.s.Remove(background, RemoveCommand{ID: "t", TurnID: old}))
	w.thread("t")
	id := w.turnOf("t")
	if id == old {
		t.Fatal("one name for two admissions")
	}
	must[*LaunchResult](t)(w.s.Launch(background, LaunchCommand{ID: "t", TurnID: id, Epoch: 1}))
	before, saves := w.read(), w.disk.saves
	label, url := "late", "https://chatgpt.com/c/old"
	for name, call := range map[string]func() error{
		"settle": func() error {
			_, err := w.s.Settle(background, SettleCommand{ID: "t", TurnID: old, Epoch: 1, Result: registry.TurnCompleted})
			return err
		},
		"begin": func() error {
			_, err := w.s.Begin(background, BeginCommand{ID: "t", TurnID: old, Epoch: 2})
			return err
		},
		"launch": func() error {
			_, err := w.s.Launch(background, LaunchCommand{ID: "t", TurnID: old, Epoch: 1})
			return err
		},
		"cancel": func() error {
			_, err := w.s.Cancel(background, CancelCommand{ID: "t", TurnID: old, Epoch: 1})
			return err
		},
		"observe": func() error {
			_, err := w.s.Observe(background, ObserveCommand{ID: "t", TurnID: old, Conversation: &url})
			return err
		},
		"edit": func() error {
			_, err := w.s.Edit(background, EditCommand{ID: "t", TurnID: old, Label: &label})
			return err
		},
		"remove": func() error {
			_, err := w.s.Remove(background, RemoveCommand{ID: "t", TurnID: old})
			return err
		},
	} {
		if err := call(); !errors.Is(err, registry.ErrStale) {
			t.Error(name, err)
		}
	}
	after := w.read()
	if after.Revision != before.Revision || w.disk.saves != saves || !slices.Equal(after.Tasks, before.Tasks) {
		t.Fatalf("%+v %+v", before, after)
	}
}
