package registry

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func TestAdmitMakesTheIdentitiesItDoesNotHave(t *testing.T) {
	w := opened(t)
	first := must[*AdmitResult](t)(w.s.Admit(background, AdmitCommand{}))
	if task := first.Task; first.Revision != 1 || task.ID != "id-1" || task.SessionID != "id-2" || task.TurnID != "id-3" ||
		task.Label != "ChatGPT task 1" || task.Lifecycle != conversation.Idle {
		t.Fatalf("%+v %+v", first.Revision, task)
	}
	w.ids.failure = errors.New("no entropy")
	_, err := w.s.Admit(background, AdmitCommand{})
	refused(t, err, ErrUnavailable)
	if w.read().Revision != 1 || w.disk.saves != 1 || w.lease.holding() {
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
			results[i], failures[i] = w.s.Admit(background, AdmitCommand{})
		}()
	}
	group.Wait()
	var revisions []uint64
	for i := range asked {
		if failures[i] == nil {
			revisions = append(revisions, results[i].Revision)
		} else if !errors.Is(failures[i], domain.ErrCapacity) {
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
	id := w.admit()
	saves := w.disk.saves
	call := func() error { _, err := w.s.Admit(background, AdmitCommand{}); return err }
	w.s.parts.Setup = taskSetup(func(context.Context) bool {
		t.Fatal("asked Computer without a lease")
		return false
	})
	w.lease.busy = true
	refused(t, call(), errExcluded)
	w.lease.busy, w.lease.failure = false, errors.New("unsafe")
	refused(t, call(), ErrUnavailable)
	if w.ids.made != 3 || w.disk.saves != saves || w.read().Revision != 1 {
		t.Fatal(w.disk.saves, w.read().Revision)
	}
	// Every other change takes no lease.
	w.run(id)
	w.lifecycle(id, conversation.Running)
}

func TestALeaseLostBeforeTheRenameRefusesAsABusyOne(t *testing.T) {
	w := opened(t)
	w.lease.lost = true
	_, err := w.s.Admit(background, AdmitCommand{})
	refused(t, err, errExcluded)
	if state := w.read(); state.Revision != 0 || len(state.Tasks) != 0 || w.disk.found || w.lease.holding() {
		t.Fatalf("%+v %v %v", state, w.disk.found, w.lease.holding())
	}
	w.lease.lost = false
	w.admit()
}

func TestAReleaseThatFailsAfterTheSaveIsOnlyLogged(t *testing.T) {
	w := opened(t)
	w.lease.released = errors.New("disk")
	w.admit()
	if len(w.disk.held().Tasks) != 1 || w.read().Revision != 1 || !slices.Equal(w.log.all, []string{"live task lease release failed"}) {
		t.Fatal(w.log.all, w.read().Revision)
	}
}

// The identity of a task does not name its admission: whatever was still on its
// way for another one finds nothing to write.
func TestACommandOfAnotherAdmissionWritesNothing(t *testing.T) {
	w := opened(t)
	id := w.admit()
	w.run(id)
	before, saves := w.read(), w.disk.saves
	label, url, old := "late", "https://chatgpt.com/c/old", "another"
	for name, call := range map[string]func() error{
		"cancel": func() error {
			_, err := w.s.Cancel(background, CancelCommand{
				ID:     id,
				TurnID: old,
			})
			return err
		},
		"observe": func() error {
			_, err := w.s.Observe(background, ObserveCommand{
				ID:           id,
				TurnID:       old,
				Conversation: &url,
			})
			return err
		},
		"edit": func() error {
			_, err := w.s.Edit(background, EditCommand{
				ID:     id,
				TurnID: old,
				Label:  &label,
			})
			return err
		},
		"remove": func() error {
			_, err := w.s.Remove(background, RemoveCommand{
				ID:     id,
				TurnID: old,
			})
			return err
		},
	} {
		if err := call(); !errors.Is(err, domain.ErrStale) {
			t.Error(name, err)
		}
	}
	after := w.read()
	if after.Revision != before.Revision || w.disk.saves != saves || !slices.Equal(after.Tasks, before.Tasks) {
		t.Fatalf("%+v %+v", before, after)
	}
}

func TestAdmitRechecksUnderTheLeaseBeforeMakingIdentities(t *testing.T) {
	w := opened(t)
	ready := true
	w.s.parts.Setup = taskSetup(func(context.Context) bool {
		if !ready && !w.lease.holding() {
			t.Fatal("checked before taking the lease")
		}
		return ready
	})
	query := StepsQuery{conversation.Command{
		Verb:     conversation.CreateTask,
		Writable: true,
		Ready:    true,
		Page:     true,
	}}
	must[*StepsResult](t)(w.s.Steps(background, query))
	w.lease.acquiring = func() { ready = false }
	got, err := w.s.Admit(background, AdmitCommand{})
	refused(t, err, domain.ErrUnverified)
	if got != nil || w.lease.count != 1 || w.lease.holding() || w.ids.made != 0 || w.disk.saves != 0 || w.read().Revision != 0 {
		t.Fatal(got, w.lease.count, w.ids.made, w.disk.saves, w.read())
	}
}

func TestAdmitRefusesWhereComputerIsNotReady(t *testing.T) {
	w := opened(t)
	w.s.parts.Setup = taskSetup(func(context.Context) bool {
		return false
	})
	_, err := w.s.Admit(background, AdmitCommand{})
	refused(t, err, domain.ErrUnverified)
	if w.lease.holding() || w.ids.made != 0 || w.disk.saves != 0 {
		t.Fatal(w.lease.holding(), w.ids.made, w.disk.saves)
	}
}
