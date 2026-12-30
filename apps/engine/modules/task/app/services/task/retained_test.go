package task

import (
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCreateRetainsExactBindingAndReplaysWithoutProvider(t *testing.T) {
	for _, p := range []task.Provider{task.Codex, task.Claude} {
		t.Run(string(p), func(t *testing.T) {
			s, j, a, f, _ := setup(p)
			create(t, s, p)
			a.binding.Model = "different-current-model"
			create(t, s, p)
			snapshot, _ := j.Read(ctx, "task-1")
			if f.calls != 1 || snapshot.Task.Binding.Model != "installed-model" || snapshot.Task.Parent.ThreadID != "parent" {
				t.Fatal("binding/replay changed")
			}
			req := request(p)
			req.Message = "changed"
			if _, err := s.Create(ctx, req); !errors.Is(err, task.ErrConflict) {
				t.Fatal(err)
			}
		})
	}
}

func TestConcurrentCreatesDispatchOnceThroughService(t *testing.T) {
	s, _, _, f, _ := setup(task.Codex)
	var wg sync.WaitGroup
	for n := 0; n < 24; n++ {
		wg.Go(func() {
			r, err := s.Create(ctx, request(task.Codex))
			if err != nil {
				t.Error(err)
			} else if r.Receipt.State != task.Known && r.Receipt.State != task.Uncertain {
				t.Error(r)
			}
		})
	}
	wg.Wait()
	if f.calls != 1 {
		t.Fatal(f.calls)
	}
}
