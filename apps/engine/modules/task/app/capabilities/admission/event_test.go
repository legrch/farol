package admission

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type blockingEventStore struct {
	*disk
	entered, release chan struct{}
}

func (s *blockingEventStore) RecordEvent(ctx context.Context, e task.ExecutionEvent) error {
	close(s.entered)
	<-s.release
	return s.disk.RecordEvent(ctx, e)
}

func TestExecutionMetadataPreservesSelectedProjectionAndCannotUndoFence(t *testing.T) {
	for _, fence := range []bool{false, true} {
		t.Run(map[bool]string{false: "current", true: "fenced"}[fence], func(t *testing.T) {
			j, m := filesystemFixture(t)
			store := &blockingEventStore{disk: m, entered: make(chan struct{}), release: make(chan struct{})}
			var record executionSink
			_, route, _ := executionOwner(t, store, &record)
			before, _ := j.Read(filesystemCtx, "task")
			event := retainedEvent(before.Task, 1)
			done := make(chan error, 1)
			go func() {
				done <- record(filesystemCtx, event)
			}()
			<-store.entered
			if fence {
				route.Fence()
			}
			close(store.release)
			err := <-done
			if !fence && err != nil || fence && !errors.Is(err, domain.ErrUnknown) {
				t.Fatal(err)
			}
			after, _ := j.Read(filesystemCtx, "task")
			if *after != *before {
				t.Fatal("metadata changed admission")
			}
			var active bool
			err = route.WithCurrent(filesystemCtx, func(b *task.CurrentBinding) error { active = b != nil; return nil })
			if !fence && (err != nil || !active) || fence && (err == nil || active) {
				t.Fatal("incorrect projection", active, err)
			}
			if fence {
				if err := route.RecordEvent(filesystemCtx, event); !errors.Is(err, domain.ErrUnavailable) {
					t.Fatal("fenced metadata retried", err)
				}
			}
		})
	}
}

func TestExecutionRetainedReadAcrossEpochNeverIssuesAdmission(t *testing.T) {
	j, _ := filesystemFixture(t)
	o, old, _ := executionOwner(t, j, new(executionSink))
	_, err := observed(filesystemCtx, old, filesystemProvider{filesystemReference(task.Codex, "create")}, "task")
	if err != nil {
		t.Fatal(err)
	}
	selection := old.Selection()
	selection.TaskEpoch++
	selection.TurnID = "later-turn"
	current, err := o.Select(selection)
	if err != nil {
		t.Fatal(err)
	}
	out, err := current.LookupRetained(filesystemCtx, "create")
	if err != nil || !out.Settled || !out.Receipt.Lifecycle.Terminal() || out.Receipt.Result != "final" {
		t.Fatal(out, err)
	}
	if _, err := current.Lookup(filesystemCtx, "create"); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("old dispatch became current", err)
	}
	if err := current.WithCurrent(filesystemCtx, func(b *task.CurrentBinding) error {
		if b != nil {
			t.Fatal("read activated newer epoch")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	selection.ParticipantID = "foreign"
	foreign, _ := o.Select(selection)
	if _, err := foreign.LookupRetained(filesystemCtx, "create"); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("foreign retained access", err)
	}
}
