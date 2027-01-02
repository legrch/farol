//go:build darwin || linux

package session

import (
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/tests/support/retained"
)

func removeAll(path string) error { return os.RemoveAll(path) }

func TestRetiredEpochNamesOnlyTheExactStep(t *testing.T) {
	s := opened(t, root(t))
	f := admit(t, s, numbered(1)).validated("checkpoint-1", 1000).offered().retired()
	retired := f.current
	next, err := retired.ActivateNextEpoch()
	check(t, err)
	if done, ok := next.Completed(); !ok || !retired.RetiredBy(next) || done.SourceEpoch != 1 || done.Request != numbered(1) {
		t.Fatal(done, ok)
	}
	other := "other"
	for name, change := range map[string]func(existing, next *session.Session){
		"binding": func(_, n *session.Session) {
			b := n.Binding()
			b.ProviderProfileID = "another"
			*n = retained.Stored(*n, codec.Member{
				Name:  "binding",
				Value: b.Value(),
			})
		},
		"unaccepted": func(e, _ *session.Session) { *e = retained.Offered(*e) },
		"phase": func(e, _ *session.Session) {
			*e = retained.Stored(*e, codec.Member{
				Name:  "phase",
				Value: string(session.HostContextConfirmed),
			})
		},
		"no op": func(e, _ *session.Session) {
			*e = retained.Stored(*e, codec.Member{
				Name:  "operation",
				Value: nil,
			})
		},
		"epoch": func(_, n *session.Session) {
			*n = retained.Stored(*n, codec.Member{
				Name:  "epoch",
				Value: 3.0,
			})
		},
		"no request": func(_, n *session.Session) {
			*n = retained.Stored(*n, codec.Member{
				Name:  "lastCompletedRequest",
				Value: nil,
			})
		},
		"checkpoint": func(_, n *session.Session) {
			*n = retained.Stored(*n, codec.Member{
				Name:  "lastCheckpointId",
				Value: other,
			})
		},
		"still busy": func(e, n *session.Session) {
			*n = retained.Stored(*n, codec.Member{
				Name:  "operation",
				Value: retained.Members(e.Value())["operation"],
			})
		},
	} {
		existing, after := retired, next
		change(&existing, &after)
		if existing.RetiredBy(after) {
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
	check(t, removeAll(disk.Keyed(s.layout.Checkpoints(binding), "checkpoint-1")))
	want("operation-1", false)
	// The head's own operation is accepted without evidence.
	check(t, removeAll(s.layout.Completion(binding, "operation-2")))
	want("operation-2", true)

	// A stored checkpoint alone cannot stand in for the accepted request.
	activePtr, err := s.FindSession(ctx, binding)
	found := activePtr != nil
	var active session.Session
	if activePtr != nil {
		active = *activePtr
	}
	check(t, err)
	done, completed := active.Completed()
	if !found || !completed {
		t.Fatal("missing active session")
	}
	crossed := done.Request
	crossed.SourceBoundary = "another"
	for _, request := range []*session.Request{&crossed, nil} {
		var value any
		if request != nil {
			value = request.Value()
		}
		changed := retained.Stored(active, codec.Member{
			Name:  "lastCompletedRequest",
			Value: value,
		})
		check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
			Next:  changed,
			Grant: nil,
		}))
		want("operation-2", false)
	}
}
