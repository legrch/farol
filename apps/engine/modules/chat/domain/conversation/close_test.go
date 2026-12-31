package conversation

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestCloseRemovesOneTaskAndFreesItsPlace(t *testing.T) {
	r := admit(t, Registry{}, 1, 2, 3, 4, 5)
	r = ok(t)(r.Close("task-2"))
	if !slices.Equal(ids(r), []string{"task-1", "task-3", "task-4", "task-5"}) || r.Revision() != 6 {
		t.Fatalf("%d %v", r.Revision(), ids(r))
	}
	if _, found := r.Tab("task-2"); found {
		t.Fatal("the closed task is still there")
	}
	refused(t, r, domain.ErrConversationMissing)(r.Close("task-2"))
	admit(t, r, 6)
}

// KNOWN defect, kept until it is fixed on its own: an unknown outcome can be
// closed, which drops the outstanding task.
func TestKNOWNAnUnknownTaskCanBeClosed(t *testing.T) {
	r := admit(t, Registry{}, 1)
	ok(t)(ok(t)(r.Observe("task-1", ActivityUnknown)).Close("task-1"))
}
