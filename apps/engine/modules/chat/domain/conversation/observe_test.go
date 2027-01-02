package conversation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// at is one task brought to a lifecycle.
func atLifecycle(t *testing.T, lifecycle Lifecycle) Registry {
	t.Helper()
	task := owned(1)
	task.Lifecycle = lifecycle
	return Registry{
		entries:  []entry{{task: task}},
		revision: 1,
	}
}

func TestObserveMapsPageActivityToTheLifecycle(t *testing.T) {
	// The result for each lifecycle above, in order.
	for activity, want := range map[Activity][]Lifecycle{
		ActivityIdle:    {Idle, TabCompleted, Cancelled, TabCompleted, Failed, Unknown},
		ActivityRunning: {Running, Running, Running, Running, Running, Running},
		ActivityUnknown: {Unknown, Unknown, Unknown, Unknown, Unknown, Unknown},
	} {
		for i, from := range lifecycles {
			r := atLifecycle(t, from)
			next := ok(t)(r.Observe("task-1", activity))
			task, _ := next.Tab("task-1")
			step := uint64(0)
			if want[i] != from {
				step = 1
			}
			if task.Lifecycle != want[i] || next.Revision() != 1+step {
				t.Errorf("%s seen %s: %s at %d, want %s", from, activity, task.Lifecycle, next.Revision(), want[i])
			}
		}
	}
	r := atLifecycle(t, Idle)
	refused(t, r, domain.ErrConversationMissing)(r.Observe("missing", ActivityRunning))
	refused(t, r, domain.ErrConversationValue)(r.Observe("task-1", "failed"))
}

func TestWindowRecordsAFailedLoadWithoutResolvingAnything(t *testing.T) {
	for opened, want := range map[bool][]Lifecycle{
		true:  {Idle, Running, Cancelled, TabCompleted, Idle, Unknown},
		false: {Failed, Running, Failed, TabCompleted, Failed, Unknown},
	} {
		for i, from := range lifecycles {
			next := ok(t)(atLifecycle(t, from).Window("task-1", opened))
			if task, _ := next.Tab("task-1"); task.Lifecycle != want[i] {
				t.Errorf("%s with opened %v: %s, want %s", from, opened, task.Lifecycle, want[i])
			}
		}
	}
	r := atLifecycle(t, Idle)
	refused(t, r, domain.ErrConversationMissing)(r.Window("missing", true))
}

func TestAClearedSummaryIsNotAnAbsentOne(t *testing.T) {
	r := admit(t, Registry{}, 1)
	// Clearing what was never there writes no null.
	cleared := ok(t)(r.SetContext("task-1", ContextSummary{Presence: Cleared}))
	if task := held(cleared, "task-1"); task != owned(1) || cleared.Revision() != 1 {
		t.Fatalf("%d %+v", cleared.Revision(), task)
	}
	r = ok(t)(r.SetContext("task-1", ContextSummary{
		Presence: Reported,
		Epoch:    1,
		Phase:    session.Active,
	}))
	r = ok(t)(r.SetContext("task-1", ContextSummary{Presence: Cleared}))
	task, _ := r.Tab("task-1")
	if task.Context.Presence != Cleared || r.Revision() != 3 {
		t.Fatalf("%d %+v", r.Revision(), task)
	}
	if again := ok(t)(r.SetContext("task-1", ContextSummary{Presence: Cleared})); again.Revision() != 3 {
		t.Fatal(again.Revision())
	}
}

func TestContextSummaryIsStoredOnItsTask(t *testing.T) {
	r := admit(t, Registry{}, 1)
	context := ContextSummary{
		Presence: Reported,
		Epoch:    2,
		Phase:    session.CheckpointRequested,
		Source:   session.CanonicalHistory,
	}
	refused(t, r, domain.ErrConversationMissing)(r.SetContext("missing", context))
	r = ok(t)(r.SetContext("task-1", context))
	want := owned(1)
	want.Context = context
	if task := held(r, "task-1"); task != want || r.Revision() != 2 {
		t.Fatalf("%d %+v", r.Revision(), task)
	}
	if again := ok(t)(r.SetContext("task-1", context)); again.Revision() != 2 {
		t.Fatal(again.Revision())
	}
	refused(t, r, domain.ErrConversationValue)(r.SetContext("task-1", ContextSummary{}))
	context.Epoch = 0
	refused(t, r, domain.ErrConversationValue)(r.SetContext("task-1", context))
}

func TestConversationURLIsStoredWithoutARevisionStep(t *testing.T) {
	r := admit(t, Registry{}, 1)
	next := ok(t)(r.SetConversation("task-1", "  https://chatgpt.com/c/a\n "))
	if next.Stored().Tasks[0].ConversationURL != "https://chatgpt.com/c/a" || next.Revision() != 1 {
		t.Fatalf("%d %+v", next.Revision(), next.Stored().Tasks[0])
	}
	if r.Stored().Tasks[0].ConversationURL != "" {
		t.Fatal("the input changed")
	}
	cleared := ok(t)(next.SetConversation("task-1", ""))
	if cleared.Stored().Tasks[0].ConversationURL != "" || cleared.Revision() != 1 {
		t.Fatalf("%+v", cleared.Stored().Tasks[0])
	}
	refused(t, r, domain.ErrConversationValue)(r.SetConversation("task-1", "/c/a"))
	refused(t, r, domain.ErrConversationMissing)(r.SetConversation("missing", "https://chatgpt.com/c/a"))
}
