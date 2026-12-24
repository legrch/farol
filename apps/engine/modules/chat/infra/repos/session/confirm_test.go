//go:build darwin || linux

package session

import (
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func removeAll(path string) error { return os.RemoveAll(path) }

func TestRetiredEpochNamesOnlyTheExactStep(t *testing.T) {
	s := opened(t, root(t))
	f := admit(t, s, numbered(1)).validated("checkpoint-1", 1000).offered().retired()
	retired := f.current
	next, err := retired.ActivateNextEpoch()
	check(t, err)
	if epoch, request, ok := retiredEpoch(retired, next); !ok || epoch != 1 || request != numbered(1) {
		t.Fatal(epoch, request, ok)
	}
	other := "other"
	for name, change := range map[string]func(existing, next *session.Session){
		"phase":      func(e, _ *session.Session) { e.Phase = session.HostContextConfirmed },
		"no op":      func(e, _ *session.Session) { e.Operation = nil },
		"epoch":      func(_, n *session.Session) { n.Epoch = 3 },
		"request":    func(_, n *session.Session) { n.LastCompletedRequest = &session.Request{} },
		"no request": func(_, n *session.Session) { n.LastCompletedRequest = nil },
		"operation":  func(_, n *session.Session) { n.LastCompletedOperationID = &other },
		"checkpoint": func(_, n *session.Session) { n.LastCheckpointID = &other },
		"still busy": func(e, n *session.Session) { n.Operation = e.Operation },
	} {
		existing, after := retired, next
		change(&existing, &after)
		if _, _, ok := retiredEpoch(existing, after); ok {
			t.Errorf("%s writes a proof", name)
		}
	}
}

// The head of an active session proves its own operation, and evidence or the
// original proves an earlier one.
func TestConfirmsOnlyProvenOperations(t *testing.T) {
	s := opened(t, root(t))
	cycle(t, s, 1)
	cycle(t, s, 2)
	want := func(operation string, ok bool) {
		t.Helper()
		got, err := s.confirmed(binding, operation)
		check(t, err)
		if got != ok {
			t.Errorf("%s: %v", operation, got)
		}
	}
	want("operation-1", true)
	want("operation-2", true)
	want("operation-9", false)
	ids, err := s.operations(binding, false)
	check(t, err)
	if len(ids) != 2 || !ids["operation-1"] || !ids["operation-2"] {
		t.Errorf("%v", ids)
	}
	// Without evidence an earlier operation needs its original checkpoint.
	check(t, removeAll(s.layout.Completion(binding, "operation-1")))
	want("operation-1", true)
	check(t, removeAll(Keyed(s.layout.Checkpoints(binding), "checkpoint-1")))
	want("operation-1", false)
	// The head's own operation is accepted without evidence.
	check(t, removeAll(s.layout.Completion(binding, "operation-2")))
	want("operation-2", true)
}
