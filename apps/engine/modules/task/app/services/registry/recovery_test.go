package registry

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// contexts is a labelled double of what keeps the tasks' conversations.
type contexts struct {
	asked   [][]string
	loaded  []bool
	found   client.ContextRecovery
	err     error
	deleted []string
	// during runs inside a recovery.
	during func(context.Context)
}

func (c *contexts) Recover(ctx context.Context, tasks []string, loaded bool) (client.ContextRecovery, error) {
	c.asked, c.loaded = append(c.asked, slices.Clone(tasks)), append(c.loaded, loaded)
	if c.during != nil {
		c.during(ctx)
	}
	return c.found, c.err
}

func (c *contexts) Delete(_ context.Context, task string) error {
	c.deleted = append(c.deleted, task)
	return c.err
}

// keeping is an opened service over contexts, whose file held the tasks that an
// earlier run admitted.
func keeping(t *testing.T, tasks int) (*world, *contexts) {
	t.Helper()
	w, kept := opened(t), &contexts{}
	for range tasks {
		w.admit()
	}
	must[*CloseResult](t)(w.s.Close(background, CloseCommand{}))
	parts := w.parts()
	parts.Contexts = kept
	w.s = New(parts)
	must[*OpenResult](t)(w.s.Open(background, OpenCommand{}))
	return w, kept
}

func (w *world) recovered() State {
	w.t.Helper()
	return must[*RecoverContextsResult](w.t)(w.s.RecoverContexts(background, RecoverContextsCommand{})).State
}

func summaries(state State) []registry.ContextSummary {
	var all []registry.ContextSummary
	for _, task := range state.Tasks {
		all = append(all, task.Context)
	}
	return all
}

var reported = registry.ContextSummary{Presence: registry.Reported, Epoch: 3, Phase: registry.ContextUnconfirmed,
	Source: registry.SourceAgent, Code: "CONTEXT_OUTCOME_UNKNOWN"}

func TestEachTaskShowsWhatWasFoundOfItsContext(t *testing.T) {
	w, kept := keeping(t, 2)
	first, second := w.recovered().Tasks[0].ID, w.recovered().Tasks[1].ID
	kept.found = client.ContextRecovery{Restored: true, Shown: map[string]registry.ContextSummary{first: reported, "gone": reported}}
	saves := w.disk.saves
	got := w.recovered()
	// A task without a view shows none, and nothing is written for it.
	if !slices.Equal(summaries(got), []registry.ContextSummary{reported, {}}) || w.disk.saves != saves+1 {
		t.Fatal(summaries(got), w.disk.saves-saves)
	}
	if !slices.Equal(kept.asked[2], []string{first, second}) || !kept.loaded[2] {
		t.Fatal(kept.asked, kept.loaded)
	}
	// What did not change is not saved again.
	if w.recovered(); w.disk.saves != saves+1 {
		t.Fatal(w.disk.saves - saves)
	}
	// Nothing to show clears what a task showed.
	kept.found = client.ContextRecovery{Restored: true}
	if got := w.recovered(); got.Tasks[0].Context != (registry.ContextSummary{Presence: registry.Cleared}) {
		t.Fatal(summaries(got))
	}
	// Nothing concluded changes nothing.
	kept.found = client.ContextRecovery{}
	saves = w.disk.saves
	if w.recovered(); w.disk.saves != saves {
		t.Fatal("written")
	}
}

func TestContextsThatCannotBeReadAreShownBlocked(t *testing.T) {
	w, kept := keeping(t, 2)
	first := w.recovered().Tasks[0].ID
	kept.found = client.ContextRecovery{Restored: true, Shown: map[string]registry.ContextSummary{first: reported}}
	w.recovered()
	kept.found = client.ContextRecovery{Code: "CONTEXT_STATE_UNREADABLE"}
	want := []registry.ContextSummary{{Presence: registry.Reported, Epoch: 3, Phase: registry.ContextBlocked,
		Code: "CONTEXT_STATE_UNREADABLE"}, {}}
	if got := summaries(w.recovered()); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestAContextThatIsNotSavedDoesNotFailTheRest(t *testing.T) {
	w, kept := keeping(t, 2)
	tasks := w.recovered().Tasks
	kept.found = client.ContextRecovery{Restored: true,
		Shown: map[string]registry.ContextSummary{tasks[0].ID: reported, tasks[1].ID: reported}}
	saves := w.disk.saves
	w.disk.next = func(registry.Stored) error { return repo.ErrRegistryUnsaved }
	if got := summaries(w.recovered()); !slices.Equal(got, []registry.ContextSummary{{}, reported}) || w.disk.saves != saves+2 {
		t.Fatal(got, w.disk.saves-saves)
	}
}

func TestARegistryThatWasNotReadNamesNoTasks(t *testing.T) {
	w, kept := keeping(t, 0)
	// Opened, and never given anything: it may stand for a lost file, also once
	// this run has added a task.
	w.recovered()
	added := w.admit()
	w.recovered()
	if !slices.Equal(kept.loaded, []bool{false, false}) || !slices.Equal(kept.asked[1], []string{added}) {
		t.Fatal(kept.asked, kept.loaded)
	}
	kept.loaded = kept.loaded[:1]
	unopened := fresh(t)
	parts := unopened.parts()
	other := &contexts{}
	parts.Contexts = other
	if _, err := New(parts).RecoverContexts(background, RecoverContextsCommand{}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	for _, asked := range []*contexts{kept, other} {
		if len(asked.loaded) != 1 || asked.loaded[0] || len(asked.asked[0]) != 0 {
			t.Fatal(asked.asked, asked.loaded)
		}
	}
}

// What the file holds after a save of unknown outcome is not known, so the
// recovery does not end as one that was done, and nothing more is written.
func TestAContextWhoseSaveIsInDoubtEndsTheRecoveryUnknown(t *testing.T) {
	w, kept := keeping(t, 2)
	tasks := w.read().Tasks
	kept.found = client.ContextRecovery{Restored: true,
		Shown: map[string]registry.ContextSummary{tasks[0].ID: reported, tasks[1].ID: reported}}
	saves := w.disk.saves
	w.disk.unsynced = true
	if _, err := w.s.RecoverContexts(background, RecoverContextsCommand{}); !errors.Is(err, ErrUnconfirmed) || w.disk.saves != saves+1 {
		t.Fatal(err, w.disk.saves-saves)
	}
}

// A recovery that waits for another change of the registry when the seal comes
// begins no write after it.
func TestARecoverySealedAtTheGateWritesNothing(t *testing.T) {
	w, kept := keeping(t, 1)
	kept.found = client.ContextRecovery{Restored: true, Shown: map[string]registry.ContextSummary{w.read().Tasks[0].ID: reported}}
	held, sealed := w.s.parts.Gate, make(chan error, 1)
	kept.during = func(ctx context.Context) {
		w.s.parts.Gate = passing{held, func() {
			go func() {
				_, err := w.s.SealContexts(background, SealContextsCommand{})
				sealed <- err
			}()
			<-ctx.Done()
		}}
	}
	saves := w.disk.saves
	if _, err := w.s.RecoverContexts(background, RecoverContextsCommand{}); !errors.Is(err, ErrUnavailable) || w.disk.saves != saves {
		t.Fatal(err, w.disk.saves-saves)
	}
	if err := <-sealed; err != nil {
		t.Fatal(err)
	}
}

// passing is a gate at which something happens before it is taken.
type passing struct {
	Gate
	before func()
}

func (g passing) Lock() {
	g.before()
	g.Gate.Lock()
}

// The file may hold a task that the state does not name.
func TestARegistryWhoseSaveIsInDoubtSweepsNothing(t *testing.T) {
	w, kept := keeping(t, 1)
	w.s.fenced = true
	_, _ = w.s.RecoverContexts(background, RecoverContextsCommand{})
	if len(kept.loaded) != 1 || kept.loaded[0] || len(kept.asked[0]) != 1 {
		t.Fatal(kept.asked, kept.loaded)
	}
}

func TestARecoveryThatCannotBeAskedIsRefused(t *testing.T) {
	w, kept := keeping(t, 1)
	kept.err = errors.New("no store")
	saves := w.disk.saves
	if _, err := w.s.RecoverContexts(background, RecoverContextsCommand{}); !errors.Is(err, ErrUnavailable) || w.disk.saves != saves {
		t.Fatal(err)
	}
	if _, err := opened(t).s.RecoverContexts(background, RecoverContextsCommand{}); !errors.Is(err, ErrUnready) {
		t.Fatal(err)
	}
}

func TestOnlyTheContextOfATaskThatIsGoneIsDeleted(t *testing.T) {
	w, kept := keeping(t, 1)
	held := w.recovered().Tasks[0].ID
	if _, err := w.s.DeleteContext(background, DeleteContextCommand{ID: held}); !errors.Is(err, ErrRetained) || len(kept.deleted) != 0 {
		t.Fatal(err, kept.deleted)
	}
	got := must[*DeleteContextResult](t)(w.s.DeleteContext(background, DeleteContextCommand{ID: "gone"}))
	kept.err = errors.New("disk")
	failed := must[*DeleteContextResult](t)(w.s.DeleteContext(background, DeleteContextCommand{ID: "gone"}))
	if !got.Deleted || failed.Deleted || !slices.Equal(kept.deleted, []string{"gone", "gone"}) {
		t.Fatal(got, failed, kept.deleted)
	}
	// Without a registry that was read, nothing proves a task gone.
	if _, err := fresh(t).s.DeleteContext(background, DeleteContextCommand{ID: "gone"}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	// Without anything that keeps contexts, none is deleted.
	if got := must[*DeleteContextResult](t)(opened(t).s.DeleteContext(background, DeleteContextCommand{ID: "gone"})); got.Deleted {
		t.Fatal("deleted")
	}
}

func TestTheSealEndsAndJoinsWhatIsUnderWay(t *testing.T) {
	w, kept := keeping(t, 1)
	kept.found = client.ContextRecovery{Restored: true}
	entered, release := make(chan struct{}), make(chan struct{})
	kept.during = func(ctx context.Context) {
		close(entered)
		<-ctx.Done()
		<-release
	}
	saves := w.disk.saves
	answered := make(chan error, 1)
	go func() {
		_, err := w.s.RecoverContexts(background, RecoverContextsCommand{})
		answered <- err
	}()
	<-entered
	bound, stop := context.WithCancel(background)
	stop()
	// A call that has not returned is not closed.
	if _, err := w.s.SealContexts(bound, SealContextsCommand{}); err == nil {
		t.Fatal("sealed over a call under way")
	}
	close(release)
	for range 2 {
		if _, err := w.s.SealContexts(background, SealContextsCommand{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-answered; !errors.Is(err, ErrUnavailable) || w.disk.saves != saves {
		t.Fatal(err, w.disk.saves-saves)
	}
	_, recovered := w.s.RecoverContexts(background, RecoverContextsCommand{})
	_, deleted := w.s.DeleteContext(background, DeleteContextCommand{ID: "gone"})
	if !errors.Is(recovered, ErrUnavailable) || !errors.Is(deleted, ErrUnavailable) || len(kept.asked) != 1 || len(kept.deleted) != 0 {
		t.Fatal(recovered, deleted, kept.asked, kept.deleted)
	}
	var absent *Service
	if _, err := absent.SealContexts(background, SealContextsCommand{}); err != nil {
		t.Fatal("no service, nothing to close")
	}
}
