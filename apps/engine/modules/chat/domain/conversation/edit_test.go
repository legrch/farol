package conversation

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestRenameAndPinKeepTheIdentities(t *testing.T) {
	r := admit(t, Registry{}, 1, 2)
	r = ok(t)(r.Rename("task-1", "Owner review"))
	r = ok(t)(r.Pin("task-2", true))
	first, second := owned(1), owned(2)
	first.Label, second.Pinned = "Owner review", true
	if !slices.Equal(r.Stored().Tasks, []Tab{second, first}) || r.Revision() != 4 {
		t.Fatalf("%d %+v", r.Revision(), r.Stored().Tasks)
	}
}

func TestPinnedTasksComeFirstAndKeepTheirOrder(t *testing.T) {
	r := admit(t, Registry{}, 1, 2, 3, 4)
	order := func(want ...string) {
		t.Helper()
		if got := ids(r); !slices.Equal(got, want) {
			t.Fatal(got)
		}
	}
	r = ok(t)(r.Pin("task-3", true))
	order("task-3", "task-1", "task-2", "task-4")
	r = ok(t)(r.Pin("task-4", true))
	order("task-3", "task-4", "task-1", "task-2")
	r = ok(t)(r.Pin("task-2", true))
	order("task-3", "task-4", "task-2", "task-1")
	r = ok(t)(r.Pin("task-3", false))
	order("task-4", "task-2", "task-3", "task-1")
	before := r.Revision()
	if r = ok(t)(r.Pin("task-3", false)); r.Revision() != before {
		t.Fatal(r.Revision())
	}
	refused(t, r, domain.ErrConversationMissing)(r.Pin("missing", true))
}

func TestRenameTrimsAndStepsOnlyForAChange(t *testing.T) {
	r := admit(t, Registry{}, 1)
	if same := ok(t)(r.Rename("task-1", "  ChatGPT task 1\t")); same.Revision() != 1 {
		t.Fatal(same.Revision())
	}
	renamed := ok(t)(r.Rename("task-1", " Review "))
	if task, _ := renamed.Tab("task-1"); task.Label != "Review" || renamed.Revision() != 2 {
		t.Fatalf("%+v", task)
	}
	refused(t, r, domain.ErrConversationValue)(r.Rename("task-1", " \t"))
	refused(t, r, domain.ErrConversationMissing)(r.Rename("missing", " "))
}
