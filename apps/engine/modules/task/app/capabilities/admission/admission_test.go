package admission

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	turncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// disk is the journal file of a test as the owner sees it. It counts what the
// owner asks of it and does to the real file what a fault would.
type disk struct {
	*taskrepo.Filesystem
	t      *testing.T
	path   string
	saved  []byte
	reads  atomic.Int32
	writes atomic.Int32
	// publishing runs once, when the owner asks for its next publication.
	publishing func()
}

func (m *disk) FindOperation(ctx context.Context, id string) (*repoport.OperationRecord, error) {
	m.reads.Add(1)
	return m.Filesystem.FindOperation(ctx, id)
}

func (m *disk) FindTask(ctx context.Context, id string) (*repoport.Snapshot, error) {
	m.reads.Add(1)
	return m.Filesystem.FindTask(ctx, id)
}

func (m *disk) publish(write func() error) error {
	if hook := m.publishing; hook != nil {
		m.publishing = nil
		hook()
	}
	err := write()
	if err == nil {
		m.writes.Add(1)
	}
	return err
}

func (m *disk) AdmitTask(ctx context.Context, p repoport.AdmitTaskParams) (out *repoport.Admission, err error) {
	err = m.publish(func() error { out, err = m.Filesystem.AdmitTask(ctx, p); return err })
	return out, err
}

func (m *disk) AdmitStop(ctx context.Context, p repoport.AdmitStopParams) (out *repoport.Admission, err error) {
	err = m.publish(func() error {
		out, err = m.Filesystem.AdmitStop(ctx, p)
		return err
	})
	return out, err
}

func (m *disk) RecordProgress(ctx context.Context, p repoport.RecordProgressParams) error {
	return m.publish(func() error { return m.Filesystem.RecordProgress(ctx, p) })
}

func (m *disk) FinishTask(ctx context.Context, p repoport.FinishTaskParams) error {
	return m.publish(func() error { return m.Filesystem.FinishTask(ctx, p) })
}

func (m *disk) RecordObservation(ctx context.Context, p repoport.RecordObservationParams) error {
	return m.publish(func() error { return m.Filesystem.RecordObservation(ctx, p) })
}

func (m *disk) RecordEvent(ctx context.Context, e task.ExecutionEvent) error {
	return m.publish(func() error { return m.Filesystem.RecordEvent(ctx, e) })
}

func (m *disk) file(name string) string { return filepath.Join(m.path, name) }

// damage puts other bytes in the place of the published image.
func (m *disk) damage(data []byte) {
	m.t.Helper()
	saved, err := os.ReadFile(m.file("journal.json"))
	if err == nil {
		m.saved = saved
		err = os.WriteFile(m.file("journal.json"), data, 0o600)
	}
	if err != nil {
		m.t.Fatal(err)
	}
}

// heal puts back what damage replaced, where it replaced anything.
func (m *disk) heal() {
	m.t.Helper()
	if m.saved == nil {
		return
	}
	if err := os.WriteFile(m.file("journal.json"), m.saved, 0o600); err != nil {
		m.t.Fatal(err)
	}
}

// doubt leaves the artifact of an unfinished publication, which fences writes.
func (m *disk) doubt() {
	m.t.Helper()
	if err := os.WriteFile(m.file("journal.pending"), []byte("partial fixture"), 0o600); err != nil {
		m.t.Fatal(err)
	}
}

// parked is a context that holds whoever asks it first until the test releases it.
// The journal asks under its mutex.
type parked struct {
	context.Context
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (p *parked) Err() error {
	p.once.Do(func() {
		close(p.entered)
		<-p.release
	})
	return nil
}

func filesystemFixture(t *testing.T) (*taskrepo.Filesystem, *disk) {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(path, "journal")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	j, err := taskrepo.OpenFilesystem(taskrepo.FilesystemRoot{
		ProfileID: "dev",
		Path:      path,
		Device:    uint64(st.Dev),
		Inode:     uint64(st.Ino),
	})
	if err != nil {
		t.Fatal(err)
	}
	// A case may have closed the journal itself.
	t.Cleanup(func() { _ = j.Close() })
	return j, &disk{
		Filesystem: j,
		t:          t,
		path:       path,
	}
}

var filesystemCtx = context.Background()

type filesystemAuthority struct {
	binding task.Binding
}

func (a filesystemAuthority) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.binding, nil
}

func (filesystemAuthority) Recheck(context.Context, task.Binding) error { return nil }

type filesystemProvider struct {
	ref task.Reference
}

func (filesystemProvider) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{Create: true}, nil
}

func (p filesystemProvider) DispatchObserved(_ context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	progress := input.Progress

	if err := progress(p.ref); err != nil {
		return task.Receipt{}, err
	}
	return task.Receipt{
		State:     task.Known,
		Reference: p.ref,
		Lifecycle: task.Running,
	}, nil
}

func (p filesystemProvider) Observe(context.Context, clientport.ObserveParams) (clientport.Observation, error) {
	return clientport.Observation{
		Reference: p.ref,
		Lifecycle: task.Completed,
		Result:    "final",
	}, nil
}

func filesystemBinding(p task.Provider) task.Binding {
	return task.Binding{
		Provider:    p,
		ProfileID:   "dev",
		HostID:      "host",
		ProjectID:   "project",
		WorkspaceID: "writer",
		Project: task.Root{
			Path:               "/fixture/project",
			Device:             "1",
			Inode:              "2",
			GitCommonDirectory: "/fixture/project/.git",
		},
		Writer: task.Root{
			Path:               "/fixture/writer",
			Device:             "1",
			Inode:              "3",
			GitCommonDirectory: "/fixture/project/.git",
		},
		ModelAlias:   "selected",
		Model:        "selected-model",
		Effort:       "high",
		ConfigDigest: "config",
	}
}

func filesystemCreate(t *testing.T, p task.Provider) (task.Intent, task.Task) {
	i := task.Intent{
		OperationID: "create",
		TaskID:      "task",
		Action:      task.Create,
		Binding:     filesystemBinding(p),
		Parent: task.Parent{
			ThreadID: "parent",
			TurnID:   "parent-turn",
		},
		Admission: task.AdmissionBinding{
			OwnerID:       "owner",
			SessionID:     "authority-session",
			TaskID:        "task",
			TaskEpoch:     1,
			ParticipantID: "participant",
			TurnID:        "farol-turn",
		},
		Digest: strings.Repeat("a", 64),
	}
	return i, restored(t, task.Stored{
		ID:      i.TaskID,
		Binding: i.Binding,
		Parent:  i.Parent,
		Admission: task.ExecutionAdmission{
			Binding: i.Admission,
			State:   task.AdmissionActive,
		},
		Run: task.Run{Lifecycle: task.Unknown},
	})
}

func filesystemReference(p task.Provider, id string) task.Reference {
	if p == task.Codex {
		return task.Reference{
			ThreadID: "thread",
			TurnID:   id,
		}
	}
	return task.Reference{
		SessionID:    "session",
		InvocationID: id,
	}
}

func filesystemLaunch(t *testing.T, j *taskrepo.Filesystem, p task.Provider) task.Task {
	t.Helper()
	i, next := filesystemCreate(t, p)
	a, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: next,
	})
	if err != nil || !a.Claimed {
		t.Fatalf("admit: %+v %v", a, err)
	}
	ref := filesystemReference(p, i.OperationID)
	if err := j.RecordProgress(filesystemCtx, repoport.RecordProgressParams{
		OperationID: i.OperationID,
		Lineage:     ref,
	}); err != nil {
		t.Fatal(err)
	}
	next = revised(t, next, func(v *task.Stored) {
		v.Run.Reference, v.Run.Lifecycle, v.Run.DispatchID = ref, task.Running, i.OperationID
	})
	if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
		OperationID: i.OperationID,
		Receipt: task.Receipt{
			State:     task.Known,
			Reference: ref,
			Lifecycle: task.Running,
		},
		Task: next,
	}); err != nil {
		t.Fatal(err)
	}
	return next
}

func filesystemComplete(t *testing.T, j *taskrepo.Filesystem) task.Task {
	t.Helper()
	before, err := j.FindTask(filesystemCtx, "task")
	if err != nil {
		t.Fatal(err)
	}
	next := before.Task
	next = revised(t, next, func(v *task.Stored) { v.Run.Lifecycle, v.Run.Result = task.Completed, "retained first result" })
	if next.Admission().State != task.AdmissionRevoked {
		next = revised(t, next, func(v *task.Stored) { v.Admission.State = task.AdmissionClosed })
	}
	if err := j.RecordObservation(filesystemCtx, repoport.RecordObservationParams{
		Snapshot: *before,
		Task:     next,
	}); err != nil {
		t.Fatal(err)
	}
	return next
}

func ownerSelection() task.CurrentBinding {
	return task.CurrentBinding{
		OwnerID:       "owner",
		SessionID:     "authority-session",
		TaskID:        "task",
		TaskEpoch:     1,
		ParticipantID: "participant",
		TurnID:        "farol-turn",
	}
}

func reservationOwner(t *testing.T, store repoport.AdmissionJournal) (*Capability, *Route, task.Intent, task.Task) {
	t.Helper()
	i, next := filesystemCreate(t, task.Claude)
	o, err := New(store, i.TaskID, &taskrepo.Standing{})
	if err != nil {
		t.Fatal(err)
	}
	b := i.Admission
	r, err := o.Select(task.CurrentBinding{
		OwnerID:       b.OwnerID,
		SessionID:     b.SessionID,
		TaskID:        b.TaskID,
		TaskEpoch:     b.TaskEpoch,
		ParticipantID: b.ParticipantID,
		TurnID:        b.TurnID,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: next,
	})
	if err != nil || out == nil || !out.Claimed {
		t.Fatalf("admit: %+v %v", out, err)
	}
	return o, r, i, next
}

func reservationCurrent(t *testing.T, route *Route, want bool) {
	t.Helper()
	current := false
	err := route.WithCurrent(filesystemCtx, func(b *task.CurrentBinding) error { current = b != nil; return nil })
	if current != want || want && err != nil {
		t.Fatalf("current=%v want=%v err=%v", current, want, err)
	}
}

// turnOver is the effect turn of the route, as composition builds one.
func turnOver(t *testing.T, route *Route, authority peerport.Authority, p clientport.Provider) capabilityport.HandoffTurn {
	t.Helper()
	turns, err := turncap.New(providerclient.Client{}, budgetcap.New(time.Now, systemclock.System{}))
	if err != nil {
		t.Fatal(err)
	}
	built, err := turns.Build(capabilityport.BuildParams{
		Route:     route,
		Over:      asClient{p: p},
		Authority: authority,
		Effects:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// asClient is a provider as the client of a lifetime. A turn reaches nothing
// else of it.
type asClient struct {
	clientport.ProfileClient
	p clientport.Provider
}

func (c asClient) Supports(ctx context.Context, b task.Binding) (task.Capabilities, error) {
	return c.p.Supports(ctx, b)
}

func (c asClient) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	return c.p.DispatchObserved(ctx, input)
}

func (c asClient) Observe(ctx context.Context, input clientport.ObserveParams) (clientport.Observation, error) {
	return c.p.Observe(ctx, input)
}

func createEffect(message string) capabilityport.HandoffEffect {
	return capabilityport.HandoffEffect{
		Action:      task.Create,
		OperationID: "create",
		TaskID:      "task",
		Message:     message,
		Selection: task.Selection{
			Provider:    task.Codex,
			ProjectID:   "project",
			WorkspaceID: "writer",
			ModelAlias:  "selected",
			Effort:      "high",
		},
	}
}

// observed stores what the provider says of a task's turn and returns the task.
func observed(ctx context.Context, journal interface {
	FindTask(context.Context, string) (*repoport.Snapshot, error)
	RecordObservation(context.Context, repoport.RecordObservationParams) error
}, p interface {
	Observe(context.Context, clientport.ObserveParams) (clientport.Observation, error)
}, id string) (task.Task, error) {
	before, err := journal.FindTask(ctx, id)
	if err != nil {
		return task.Task{}, err
	}
	current := before.Task
	if before.Pending != "" || current.Run().Lifecycle != task.Running {
		return current, nil
	}
	seen, err := p.Observe(ctx, clientport.ObserveParams{
		Binding: current.Binding(),
		At:      current.Reference(),
	})
	if err != nil {
		return task.Task{}, err
	}
	next, err := current.Observe(seen.Reference, seen.Lifecycle, seen.Result)
	if err != nil {
		return task.Task{}, err
	}
	return next, journal.RecordObservation(ctx, repoport.RecordObservationParams{
		Snapshot: *before,
		Task:     next,
	})
}

type countingProvider struct {
	filesystemProvider
	sent *int
}

func (p countingProvider) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	*p.sent++
	return p.filesystemProvider.DispatchObserved(ctx, input)
}

// executionSink is the sink of observed events that the service hands to its
// provider, kept for a test to report through after the dispatch.
type executionSink func(context.Context, task.ExecutionEvent) error

type sinkProvider struct {
	filesystemProvider
	sink *executionSink
}

func (p sinkProvider) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	d, progress, event := input.Dispatch, input.Progress, input.Record

	*p.sink = event
	return p.filesystemProvider.DispatchObserved(ctx, clientport.DispatchObservedParams{
		Dispatch: d,
		Progress: progress,
		Record:   event,
	})
}

func executionOwner(t *testing.T, store repoport.AdmissionJournal, sink *executionSink) (*Capability, *Route, capabilityport.HandoffTurn) {
	t.Helper()
	o, err := New(store, "task", &taskrepo.Standing{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := o.Select(task.CurrentBinding{
		OwnerID:       "owner",
		SessionID:     "authority-session",
		TaskID:        "task",
		TaskEpoch:     1,
		ParticipantID: "participant",
		TurnID:        "farol-turn",
	})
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

func retainedEvent(t task.Task, n uint64) task.ExecutionEvent {
	return task.ExecutionEvent{
		RunID:           t.ID(),
		DispatchID:      t.DispatchID(),
		EventID:         "event",
		StreamID:        "stream",
		Generation:      1,
		SourceSequence:  n,
		TimestampMillis: 100,
		Kind:            task.ToolStarted,
		Source:          task.RuntimeEvidence,
		Reference:       t.Reference(),
		ItemID:          "item",
	}
}

func restored(t *testing.T, s task.Stored) task.Task {
	t.Helper()
	v, err := task.Rehydrate(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// revised is the task with some of its parts stored differently.
func revised(t *testing.T, v task.Task, change func(*task.Stored)) task.Task {
	t.Helper()
	s := task.Stored{
		Admission: v.Admission(),
		ID:        v.ID(),
		Binding:   v.Binding(),
		Parent:    v.Parent(),
		Run:       v.Run(),
	}
	change(&s)
	return restored(t, s)
}
