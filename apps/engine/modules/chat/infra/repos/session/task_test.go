//go:build darwin || linux

package session

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
	"github.com/legrch/farol/tests/support/retained"
)

func TestBoundsRetentionAndDeletesOnlyTheExactTask(t *testing.T) {
	s := opened(t, root(t), func(l *Limits) { l.Retention = 2 })
	for i := 1; i <= 3; i++ {
		cycle(t, s, i)
	}
	holds(t, s, binding, "checkpoint-1", false)
	holds(t, s, binding, "checkpoint-2", true)
	other := otherBinding("task-harbor")
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(other),
		Grant: nil,
	}))
	check(t, s.PutCheckpoint(ctx, loose(t, other, "checkpoint-harbor", 4000)))
	check(t, s.DeleteTask(ctx, binding))
	check(t, s.DeleteTask(ctx, binding))
	if storedSession, err := s.FindSession(ctx, binding); storedSession != nil || err != nil {
		t.Error(storedSession != nil, err)
	}
	holds(t, s, binding, "checkpoint-3", false)
	for i := 1; i <= 3; i++ {
		if storedOriginal, err := s.FindOriginal(ctx, repoport.TraceParams{
			Binding:     binding,
			OperationID: numbered(i).OperationID,
		}); storedOriginal != nil || err != nil {
			t.Error(storedOriginal != nil, err)
		}
	}
	holds(t, s, other, "checkpoint-harbor", true)
	// A task that comes back is made durable again.
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}))
}

// Three compactions under a retention of two, the third left in a state that
// is not over.
func TestKeepsEverythingWhileAnOperationIsNotProvenOver(t *testing.T) {
	third := func(t *testing.T, s *Repo) *flight {
		cycle(t, s, 1)
		cycle(t, s, 2)
		return admit(t, s, numbered(3))
	}
	for name, c := range map[string]struct {
		leave func(*testing.T, *Repo)
		code  string
	}{
		"unknown": {func(t *testing.T, s *Repo) {
			f := third(t, s)
			f.save(retained.Begun(f.current, f.request), nil)
			f.save(f.current.RequestCheckpoint())
			f.save(f.current.MarkSummaryDispatchObserved())
			f.save(retained.Unknown(f.current, "FIXTURE_UNKNOWN"), nil)
			f.release()
		}, ""},
		"withheld": {func(t *testing.T, s *Repo) { third(t, s).validated("checkpoint-3", 3000).offered().release() }, ""},
		"unreleased": {func(t *testing.T, s *Repo) {
			cycle(t, s, 1)
			cycle(t, s, 2)
			cycle(t, s, 3)
			got, err := s.AdmitAttempt(ctx, session.Admission{
				Binding:     binding,
				SourceEpoch: 3,
				Request:     numbered(3),
			})
			check(t, err)
			if got.Grant == nil {
				t.Fatalf("%+v", got)
			}
		}, ""},
		"fence changed": {func(t *testing.T, s *Repo) {
			for i := 1; i <= 3; i++ {
				cycle(t, s, i)
			}
			currentPtr, err := s.FindSession(ctx, binding)
			var current session.Session
			if currentPtr != nil {
				current = *currentPtr
			}
			check(t, err)
			current = retained.Stored(current, codec.Member{
				Name:  "epoch",
				Value: float64(current.SourceEpoch() + 1),
			})
			check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
				Next:  current,
				Grant: nil,
			}))
		}, ""},
		"admission changed": {func(t *testing.T, s *Repo) {
			for i := 1; i <= 3; i++ {
				cycle(t, s, i)
			}
			request := numbered(1)
			path, _ := s.admissionFiles(session.Admission{
				Binding:     binding,
				SourceEpoch: 1,
				Request:     request,
			})
			data, err := document.EncodeAdmission(session.Admission{
				Binding:     binding,
				SourceEpoch: 2,
				Request:     request,
			})
			check(t, err)
			put(t, path, string(data), 0o600)
		}, "CONTEXT_COMPLETION_ADMISSION_MISMATCH"},
		"missing proof": {func(t *testing.T, s *Repo) {
			for i := 1; i <= 3; i++ {
				cycle(t, s, i)
			}
			check(t, removeAll(s.layout.Completion(binding, "operation-1")))
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := opened(t, root(t), func(l *Limits) { l.Retention = 2 })
			c.leave(t, s)
			before := files(t, s.layout.Root)
			code := c.code
			if code == "" {
				code = "CONTEXT_PUBLICATION_TASK_RETAINED"
			}
			refusal(t, s.DeleteTask(ctx, binding), code)
			for path, text := range files(t, s.layout.Root) {
				if before[path] != text {
					t.Errorf("%s changed", path)
				}
			}
			if len(files(t, s.layout.Root)) != len(before) {
				t.Error("a record is gone")
			}
		})
	}
}

// A process that ended before it gave its lease back leaves it, and no later
// compaction takes it over: the deletion does, but only from the dead.
func TestDeletesPastTheLeaseOfAProcessThatIsGone(t *testing.T) {
	dir := root(t)
	ended := as(opened(t, dir), 4101, 'a', true)
	cycle(t, ended, 1)
	admit(t, ended, numbered(2))
	refusal(t, as(opened(t, dir), 4102, 'b', true).DeleteTask(ctx, binding), "CONTEXT_ADMISSION_OWNER_AMBIGUOUS")
	s := as(opened(t, dir), 4102, 'b', false)
	check(t, s.DeleteTask(ctx, binding))
	if storedSession, err := s.FindSession(ctx, binding); storedSession != nil || err != nil {
		t.Error(storedSession != nil, err)
	}
	if _, err := os.Stat(leaseFile(t, s)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the lease is still there", err)
	}
}

func TestListsEveryTaskDirectory(t *testing.T) {
	s := opened(t, root(t))
	if got, err := s.ListTasks(ctx); len(got) != 0 || err != nil {
		t.Fatal(got, err)
	}
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}))
	broken := strings.Repeat("0", 64)
	check(t, os.Mkdir(s.layout.Tasks()+"/"+broken, 0o700))
	put(t, s.layout.Tasks()+"/"+strings.Repeat("1", 64), "not a directory", 0o600)
	check(t, os.Mkdir(s.layout.Tasks()+"/other", 0o700))
	got, err := s.ListTasks(ctx)
	check(t, err)
	if len(got) != 3 || got[0].Readable || got[0].Key != broken || got[1].Readable {
		t.Fatalf("%+v", got)
	}
	// Without a session record and a summary request nothing was asked there;
	// with a request, its owner is unknown and it stays unreadable.
	if !got[0].Unstored || got[1].Unstored {
		t.Fatalf("%+v", got)
	}
	check(t, os.Mkdir(s.layout.Tasks()+"/"+broken+"/summary-attempts", 0o700))
	put(t, s.layout.Tasks()+"/"+broken+"/summary-attempts/request.json", "{}", 0o600)
	if got, err := s.ListTasks(ctx); err != nil || got[0].Unstored || got[0].Readable {
		t.Fatalf("%+v %v", got, err)
	}
	if !got[2].Readable || got[2].Binding != binding {
		t.Errorf("%+v", got[2])
	}
}

func TestRefusesToDeleteWhatIsNotItsOwnDirectory(t *testing.T) {
	s := opened(t, root(t))
	check(t, s.directory(s.layout.Tasks()))
	check(t, os.Symlink(t.TempDir(), s.layout.Task(binding)))
	refusal(t, s.DeleteTask(ctx, binding), "CONTEXT_TASK_DIRECTORY_UNSAFE")
}

// A removal that cannot be made durable may or may not have happened.
func TestAnUndurableRemovalIsUnproven(t *testing.T) {
	s := opened(t, root(t))
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}))
	s.disk = disk.Over(func(step string, do func() error) error {
		if step == "parent" {
			return errors.New("no sync")
		}
		return do()
	})
	doubt(t, s.DeleteTask(ctx, binding), "no sync")
}
