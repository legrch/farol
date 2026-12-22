package registry

import (
	"slices"
	"strings"
	"testing"
)

func TestAdmitsCallerIdentitiesAndAdvancesTheRevision(t *testing.T) {
	r := ok(t)(Registry{}.AdmitOwner("task-1", "session-1", "turn-1"))
	if r.Revision() != 1 || !slices.Equal(r.Stored().Tasks, []Task{owned(1)}) {
		t.Fatalf("%d %+v", r.Revision(), r.Stored().Tasks)
	}
}

func TestKeepsFiveTasksAndRefusesASixthWithoutReplacingOne(t *testing.T) {
	r := admit(t, Registry{}, 1, 2, 3, 4, 5)
	refused(t, r, ErrCapacity)(r.AdmitOwner("task-6", "session-6", "turn-6"))
	refused(t, r, ErrCapacity)(r.AdmitThread("thread", "turn-6"))
	want := []Task{owned(1), owned(2), owned(3), owned(4), owned(5)}
	if r.Revision() != 5 || !slices.Equal(r.Stored().Tasks, want) {
		t.Fatalf("%d %+v", r.Revision(), r.Stored().Tasks)
	}
}

func TestEveryLifecycleCountsAgainstTheLimit(t *testing.T) {
	r := admit(t, Registry{}, 1, 2, 3, 4, 5)
	r = ok(t)(r.Observe("task-1", ActivityUnknown))
	r = ok(t)(r.Observe("task-2", ActivityRunning))
	r = ok(t)(r.Observe("task-2", ActivityIdle))
	refused(t, r, ErrCapacity)(r.AdmitOwner("task-6", "session-6", "turn-6"))
}

// The limit is answered before the identities are compared.
func TestAFullRegistryAnswersADuplicateWithTheLimit(t *testing.T) {
	r := admit(t, Registry{}, 1, 2, 3, 4, 5)
	refused(t, r, ErrCapacity)(r.AdmitOwner("task-1", "session-1", "turn-1"))
}

func TestRefusesADuplicateTaskSessionOrTurn(t *testing.T) {
	r := admit(t, Registry{}, 1)
	refused(t, r, ErrDuplicate)(r.AdmitOwner("task-1", "session-1", "turn-1"))
	refused(t, r, ErrDuplicate)(r.AdmitOwner("task-1", "session-2", "turn-2"))
	refused(t, r, ErrDuplicate)(r.AdmitOwner("task-2", "session-1", "turn-2"))
	refused(t, r, ErrDuplicate)(r.AdmitOwner("task-3", "session-3", "turn-1"))
	refused(t, r, ErrDuplicate)(r.AdmitThread("task-1", "turn-2"))
	refused(t, r, ErrDuplicate)(r.AdmitThread("session-1", "turn-2"))
	if r.Revision() != 1 {
		t.Fatal(r.Revision())
	}
}

func TestComparesAnIdentityWithItsOwnKindOnly(t *testing.T) {
	r := ok(t)(Registry{}.AdmitThread("thread-1", "turn-1"))
	// Another task may use, as one kind, a value this one holds as another.
	r = ok(t)(r.AdmitOwner("turn-1", "other", "thread-1"))
	r = ok(t)(r.AdmitOwner("other", "turn-1", "other"))
	if len(r.Live()) != 3 {
		t.Fatalf("%+v", r.Stored().Tasks)
	}
}

func TestAThreadIsAdmittedRunning(t *testing.T) {
	r := ok(t)(Registry{}.AdmitThread("thread-1", "turn-1"))
	want := Task{
		ID: "thread-1", SessionID: "thread-1", TurnID: "turn-1", Label: "Codex task 1",
		RequestedModel: "Account default", RequestedMode: "Account default", Lifecycle: Running,
	}
	if task, _ := r.Task("thread-1"); held(r, "thread-1") != want || task.TurnInFlight {
		t.Fatalf("%+v", task)
	}
}

func TestLabelsTakeTheFirstFreeNumberOfTheirKind(t *testing.T) {
	r := admit(t, Registry{}, 1, 2, 3)
	r = ok(t)(r.Close("task-2"))
	r = ok(t)(r.AdmitThread("thread-1", "t1"))
	r = ok(t)(r.AdmitOwner("again", "again", "again"))
	r = ok(t)(r.Rename("thread-1", "ChatGPT task 4"))
	r = ok(t)(r.AdmitOwner("last", "last", "last"))
	for id, label := range map[string]string{"again": "ChatGPT task 2", "last": "ChatGPT task 5"} {
		if task, _ := r.Task(id); task.Label != label {
			t.Fatalf("%s is %q, want %q", id, task.Label, label)
		}
	}
}

func TestRefusesAnIdentityOutsideItsBounds(t *testing.T) {
	var r Registry
	long := strings.Repeat("i", 121)
	for _, identity := range []string{"", long} {
		refused(t, r, ErrValue)(r.AdmitOwner(identity, "s", "t"))
		refused(t, r, ErrValue)(r.AdmitOwner("i", identity, "t"))
		refused(t, r, ErrValue)(r.AdmitOwner("i", "s", identity))
		refused(t, r, ErrValue)(r.AdmitThread(identity, "t"))
		refused(t, r, ErrValue)(r.AdmitThread("i", identity))
	}
	// A bad value is refused as one, also by a full registry.
	full := admit(t, r, 1, 2, 3, 4, 5)
	refused(t, full, ErrValue)(full.AdmitOwner("", "s", "t"))
}
