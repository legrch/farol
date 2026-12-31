package registry

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func (w *world) recovered() State {
	w.t.Helper()
	return must[*RecoverContextsResult](w.t)(w.s.RecoverContexts(background, RecoverContextsCommand{})).State
}

func summaries(state State) []conversation.ContextSummary {
	var all []conversation.ContextSummary
	for _, task := range state.Tasks {
		all = append(all, task.Context)
	}
	return all
}

var reported = conversation.ContextSummary{Presence: conversation.Reported, Epoch: 3, Phase: conversation.ContextUnconfirmed,
	Source: conversation.SourceAgent, Code: "CONTEXT_OUTCOME_UNKNOWN"}

func TestEachTaskShowsWhatWasFoundOfItsContext(t *testing.T) {
	w, kept := keeping(t, 2)
	first, second := w.recovered().Tasks[0].ID, w.recovered().Tasks[1].ID
	kept.found = capability.ContextRecovery{Restored: true, Shown: map[string]conversation.ContextSummary{first: reported, "gone": reported}}
	saves := w.disk.saves
	got := w.recovered()
	// A task without a view shows none, and nothing is written for it.
	if !slices.Equal(summaries(got), []conversation.ContextSummary{reported, {}}) || w.disk.saves != saves+1 {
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
	kept.found = capability.ContextRecovery{Restored: true}
	if got := w.recovered(); got.Tasks[0].Context != (conversation.ContextSummary{Presence: conversation.Cleared}) {
		t.Fatal(summaries(got))
	}
	// Nothing concluded changes nothing.
	kept.found = capability.ContextRecovery{}
	saves = w.disk.saves
	if w.recovered(); w.disk.saves != saves {
		t.Fatal("written")
	}
}

func TestContextsThatCannotBeReadAreShownBlocked(t *testing.T) {
	w, kept := keeping(t, 2)
	first := w.recovered().Tasks[0].ID
	kept.found = capability.ContextRecovery{Restored: true, Shown: map[string]conversation.ContextSummary{first: reported}}
	w.recovered()
	kept.found = capability.ContextRecovery{Code: "CONTEXT_STATE_UNREADABLE"}
	want := []conversation.ContextSummary{{Presence: conversation.Reported, Epoch: 3, Phase: conversation.ContextBlocked,
		Code: "CONTEXT_STATE_UNREADABLE"}, {}}
	if got := summaries(w.recovered()); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestAContextThatIsNotSavedDoesNotFailTheRest(t *testing.T) {
	w, kept := keeping(t, 2)
	tasks := w.recovered().Tasks
	kept.found = capability.ContextRecovery{Restored: true,
		Shown: map[string]conversation.ContextSummary{tasks[0].ID: reported, tasks[1].ID: reported}}
	saves := w.disk.saves
	w.disk.next = func(conversation.Stored) error { return repo.ErrRegistryUnsaved }
	if got := summaries(w.recovered()); !slices.Equal(got, []conversation.ContextSummary{{}, reported}) || w.disk.saves != saves+2 {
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
	kept.found = capability.ContextRecovery{Restored: true,
		Shown: map[string]conversation.ContextSummary{tasks[0].ID: reported, tasks[1].ID: reported}}
	saves := w.disk.saves
	w.disk.unsynced = true
	if _, err := w.s.RecoverContexts(background, RecoverContextsCommand{}); !errors.Is(err, errUnconfirmed) || w.disk.saves != saves+1 {
		t.Fatal(err, w.disk.saves-saves)
	}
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
	if _, err := opened(t).s.RecoverContexts(background, RecoverContextsCommand{}); !errors.Is(err, errUnready) {
		t.Fatal(err)
	}
}
