//go:build darwin || linux

package session

import (
	"sync"
	"sync/atomic"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/tests/support/retained"
)

func attemptAt(operation string, phase session.Progress) session.Attempt {
	return session.Attempt{
		OperationID:    operation,
		Binding:        binding,
		Source:         session.RetainedAgent,
		SourceBoundary: "boundary-1",
		Phase:          phase,
	}
}

func TestListsEveryAttemptAndRefusesPastAnUnreadableOne(t *testing.T) {
	s := opened(t, root(t))
	if got, err := s.ListAttempts(ctx, binding); len(got) != 0 || err != nil {
		t.Fatal(got, err)
	}
	for _, operation := range []string{"operation-1", "operation-2"} {
		laid(t, disk.Keyed(s.layout.Attempts(binding), operation), retained.Attempt(attemptAt(operation, session.Prepared)))
	}
	if got, err := s.ListAttempts(ctx, binding); len(got) != 2 || err != nil {
		t.Fatal(got, err)
	}
	check(t, s.DeleteAttempt(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "operation-1",
	}))
	if got, err := s.ListAttempts(ctx, binding); len(got) != 1 || err != nil {
		t.Fatal(got, err)
	}
	put(t, disk.Keyed(s.layout.Attempts(binding), "operation-3"), "{", 0o600)
	_, err := s.ListAttempts(ctx, binding)
	refusal(t, err, "CONTEXT_SUMMARY_ATTEMPT_CORRUPT")
	_, err = s.FindAttempt(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "",
	})
	refusal(t, err, "CONTEXT_SUMMARY_ATTEMPT_ID_INVALID")
	refusal(t, s.DeleteAttempt(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "",
	}), "CONTEXT_SUMMARY_ATTEMPT_ID_INVALID")
}

// raced runs second while first stands between what it read and what it is
// about to publish, and returns both answers.
func raced(t *testing.T, dir string, first, second func(*Repo) error) (error, error) {
	t.Helper()
	store := opened(t, dir)
	paused, resume, waiting := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var stood atomic.Bool
	var told sync.Once
	store.disk = disk.Over(func(step string, do func() error) error {
		if step == "create" && stood.CompareAndSwap(false, true) {
			close(paused)
			<-resume
		}
		return do()
	})
	store.contended = func() { told.Do(func() { close(waiting) }) }
	one, two := make(chan error, 1), make(chan error, 1)
	go func() { one <- first(store) }()
	<-paused
	go func() { two <- second(store) }()
	// Either second waits for first, or it has run beside it.
	select {
	case <-waiting:
	case err := <-two:
		two <- err
	}
	close(resume)
	return <-one, <-two
}

// Whoever holds the context's owner lock finishes before a save or a release.
func TestSaveAndReleaseWaitForTheOwnerOfTheContext(t *testing.T) {
	for name, call := range map[string]func(*Repo, *flight) error{
		"save": func(s *Repo, f *flight) error {
			return s.SaveSession(ctx, repoport.SaveSessionParams{
				Next:  retained.Unknown(f.current, "LATE"),
				Grant: &f.grant,
			})
		},
		"release": func(s *Repo, f *flight) error { return s.ReleaseGrant(ctx, f.grant) },
	} {
		t.Run(name, func(t *testing.T) {
			s := opened(t, root(t))
			f, _ := pending(t, s)
			waiting, done := make(chan struct{}), make(chan error, 1)
			s.contended = func() { close(waiting) }
			unlock := s.owner(binding)
			go func() { done <- call(s, f) }()
			select {
			case <-waiting:
			case err := <-done:
				t.Fatal("answered beside the owner", err)
			}
			unlock()
			check(t, <-done)
		})
	}
}

// A task that is deleted beside an admission keeps what was admitted.
func TestASecondCallerCannotRollEvidenceBack(t *testing.T) {
	t.Run("deleted task", func(t *testing.T) {
		dir := root(t)
		var admitted session.Admitted
		one, two := raced(t, dir, func(s *Repo) (err error) {
			admitted, err = s.AdmitAttempt(ctx, session.Admission{
				Binding:     binding,
				SourceEpoch: 1,
				Request:     asked,
			})
			return err
		}, func(s *Repo) error { return s.DeleteTask(ctx, binding) })
		check(t, one)
		if admitted.Grant == nil {
			t.Errorf("%+v", admitted)
		}
		refusal(t, two, "CONTEXT_PUBLICATION_TASK_RETAINED")
	})
}
