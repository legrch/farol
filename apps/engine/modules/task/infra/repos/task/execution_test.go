package task

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
)

func retainedEvent(t task.Task, n uint64) task.ExecutionEvent {
	return task.ExecutionEvent{RunID: t.ID, DispatchID: t.DispatchID, EventID: "event", StreamID: "stream", Generation: 1, SourceSequence: n, TimestampMillis: 100, Kind: task.ToolStarted, Source: task.RuntimeEvidence, Reference: t.Reference, ItemID: "item"}
}
func TestFilesystemExecutionMetadataRestartsWithoutTouchingAdmissionOrReceipts(t *testing.T) {
	j, m := filesystemFixture(t)
	next := filesystemLaunch(t, j, task.Codex)
	before, _ := j.Read(filesystemCtx, next.ID)
	if err := j.RecordEvent(filesystemCtx, retainedEvent(next, 1)); err != nil {
		t.Fatal(err)
	}
	after, _ := j.Read(filesystemCtx, next.ID)
	if *after != *before {
		t.Fatal("metadata changed task/admission")
	}
	again, err := newFilesystem(m, "dev")
	if err != nil {
		t.Fatal(err)
	}
	op, _ := again.Lookup(filesystemCtx, next.DispatchID)
	if len(op.Events.Events) != 1 || op.Receipt.Lifecycle != task.Running {
		t.Fatal(op)
	}
	originalWrites := m.writes
	if err := again.RecordEvent(filesystemCtx, retainedEvent(next, 1)); err != nil || m.writes != originalWrites {
		t.Fatal("duplicate republished", err)
	}
	terminal := filesystemComplete(t, again)
	if err := again.RecordEvent(filesystemCtx, retainedEvent(terminal, 2)); !errors.Is(err, task.ErrState) {
		t.Fatal("late metadata reopened terminal", err)
	}
	if strings.Contains(string(m.data), "PRIVATE_TRANSCRIPT") {
		t.Fatal("transcript retained")
	}
}
func TestFilesystemEventPublicationUnknownKeepsExistingEffectFence(t *testing.T) {
	j, m := filesystemFixture(t)
	next := filesystemLaunch(t, j, task.Codex)
	m.failAfter = true
	if err := j.RecordEvent(filesystemCtx, retainedEvent(next, 1)); !errors.Is(err, task.ErrUnknown) {
		t.Fatal(err)
	}
	if err := j.RecordEvent(filesystemCtx, retainedEvent(next, 2)); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("unknown retried", err)
	}
	op, err := j.Lookup(filesystemCtx, next.DispatchID)
	if err != nil || len(op.Events.Events) != 1 {
		t.Fatal("published metadata lost", op, err)
	}
}

type blockingEventStore struct {
	*Filesystem
	entered, release chan struct{}
}

func (s *blockingEventStore) RecordEvent(ctx context.Context, e task.ExecutionEvent) error {
	close(s.entered)
	<-s.release
	return s.Filesystem.RecordEvent(ctx, e)
}

// executionSink is the sink of observed events that the service hands to its
// provider, kept for a test to report through after the dispatch.
type executionSink func(context.Context, task.ExecutionEvent) error

type sinkProvider struct {
	filesystemProvider
	sink *executionSink
}

func (p sinkProvider) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, event func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	*p.sink = event
	return p.filesystemProvider.DispatchObserved(ctx, d, progress, event)
}

func executionOwner(t *testing.T, store repo.AdmissionJournal, sink *executionSink) (*Owner, *Route, capability.HandoffTurn) {
	t.Helper()
	o, err := New(store, "task")
	if err != nil {
		t.Fatal(err)
	}
	r, err := o.Select(task.CurrentBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "farol-turn"})
	if err != nil {
		t.Fatal(err)
	}
	s := turnOver(t, r, filesystemAuthority{filesystemBinding(task.Codex)}, sinkProvider{filesystemProvider{filesystemReference(task.Codex, "create")}, sink})
	_, err = s.Apply(filesystemCtx, createEffect("bounded fixture"))
	if err != nil {
		t.Fatal(err)
	}
	return o, r, s
}
func TestExecutionMetadataPreservesSelectedProjectionAndCannotUndoFence(t *testing.T) {
	for _, fence := range []bool{false, true} {
		t.Run(map[bool]string{false: "current", true: "fenced"}[fence], func(t *testing.T) {
			j, _ := filesystemFixture(t)
			store := &blockingEventStore{Filesystem: j, entered: make(chan struct{}), release: make(chan struct{})}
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
			if !fence && err != nil || fence && !errors.Is(err, task.ErrUnknown) {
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
				if err := route.RecordEvent(filesystemCtx, event); !errors.Is(err, task.ErrUnavailable) {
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
	if _, err := current.Lookup(filesystemCtx, "create"); !errors.Is(err, task.ErrIdentity) {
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
	if _, err := foreign.LookupRetained(filesystemCtx, "create"); !errors.Is(err, task.ErrIdentity) {
		t.Fatal("foreign retained access", err)
	}
}

// observed stores what the provider says of a task's turn and returns the task.
func observed(ctx context.Context, journal interface {
	Read(context.Context, string) (*repo.Snapshot, error)
	Observe(context.Context, repo.Snapshot, task.Task) error
}, provider interface {
	Observe(context.Context, task.Binding, task.Reference) (client.Observation, error)
}, id string) (task.Task, error) {
	before, err := journal.Read(ctx, id)
	if err != nil {
		return task.Task{}, err
	}
	current := before.Task
	if !current.CanObserve(before.Pending) {
		return current, nil
	}
	seen, err := provider.Observe(ctx, current.Binding, current.Reference)
	if err != nil {
		return task.Task{}, err
	}
	next, err := current.Observe(seen.Reference, seen.Lifecycle, seen.Result)
	if err != nil {
		return task.Task{}, err
	}
	return next, journal.Observe(ctx, *before, next)
}

// turnOver is the effect turn of the route, as composition builds one.
func turnOver(t *testing.T, route *Route, authority peer.Authority, provider client.Provider) capability.HandoffTurn {
	t.Helper()
	turns, err := turn.New(intent.Fingerprint, providerclient.NewProgress, budget.New(time.Now, context.WithDeadline))
	if err != nil {
		t.Fatal(err)
	}
	built, err := turns.Build(route, asClient{provider: provider}, authority, true)
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// asClient is a provider as the client of a lifetime. A turn reaches nothing
// else of it.
type asClient struct {
	client.ProfileClient
	provider client.Provider
}

func (c asClient) Supports(ctx context.Context, b task.Binding) (task.Capabilities, error) {
	return c.provider.Supports(ctx, b)
}

func (c asClient) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, record func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	return c.provider.DispatchObserved(ctx, d, progress, record)
}

func (c asClient) Observe(ctx context.Context, b task.Binding, at task.Reference) (client.Observation, error) {
	return c.provider.Observe(ctx, b, at)
}

func createEffect(message string) capability.HandoffEffect {
	return capability.HandoffEffect{Action: task.Create, OperationID: "create", TaskID: "task", Message: message,
		Selection: task.Selection{Provider: task.Codex, ProjectID: "project", WorkspaceID: "writer", ModelAlias: "selected", Effort: "high"}}
}
