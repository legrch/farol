package settings

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const (
	computerID = "00000000-0000-4000-8000-000000000001"
	folderID   = "00000000-0000-4000-8000-000000000002"
)

var errPort = errors.New("PORT_FAILURE")

// stopRefusal is the access store's refusal under a pending original Stop,
// which names it.
type stopRefusal struct{}

func (stopRefusal) Error() string        { return "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" }
func (stopRefusal) Kind() failure.Kind   { return failure.Refused }
func (stopRefusal) Is(target error) bool { return target == journal.ErrStopPending }

var errStop error = stopRefusal{}

// world is every port: a file in memory and the owners around it, each with the
// failure a test gives it, and the order they were asked in.
type world struct {
	// full is a volume that takes no write as large as a publication.
	full error
	// now is the owner's clock.
	now   time.Time
	t     *testing.T
	file  *document.Object
	asked []string
	// save fails before the replacement, submit after it.
	save, submit, withdraw, publish, tasks error
	// stays has a save that was sent leave the old document.
	stays bool
	// hold is the engine's own stop of serving.
	hold error
	// loads fails that many of the next readings.
	loads   int
	moved   bool
	ready   bool
	held    bool
	invalid bool
	// approved says the access store ever held an approval; history fails that
	// question.
	approved bool
	history  error
	// restricted says a pending original Stop restricts the access store.
	restricted bool
	// fenced is set from whichever call marks a loss.
	fenced atomic.Bool
	// on runs inside the named port call, before it answers.
	on      map[string]func()
	onFence func()
	// served says an approval is served: a withdrawal ends it, also a failed one.
	served       bool
	publications int
	// published is the document of the last publication, judged the revision
	// the model policy was last asked about.
	published *document.Object
	judged    uint64
	// carried is the measurement the last publication or amendment was given. amend
	// fails telling it, and gone says that nobody took what was told.
	carried *settings.Controls
	amend   error
	gone    bool
	// bounded says the last withdrawal had a deadline of its own.
	bounded bool
	mark    mark
}

// mark is the mark of what is withheld, in memory: what it holds, the failures a
// test gives it and what was asked of it.
type mark struct {
	held          settings.HeldAccess
	write, remove error
	asked         []string
	hang          map[string]chan struct{}
}

// systemTimers are the runtime's timers; inside a synctest bubble they follow its
// clock.
type systemTimers struct{}

func (systemTimers) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	t := time.NewTimer(d)
	return t.C, t.Stop
}

func (systemTimers) Ticker(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

// hangs has the next such call wait until the test lets it go.
func (m *mark) hangs(call string) (release func()) {
	gate := make(chan struct{})
	if m.hang == nil {
		m.hang = map[string]chan struct{}{}
	}
	m.hang[call] = gate
	return func() { close(gate) }
}

func (m *mark) reached(call string) {
	if gate := m.hang[call]; gate != nil {
		delete(m.hang, call)
		<-gate
	}
}

func (m *mark) Read() settings.HeldAccess {
	m.reached("read")
	return m.held
}

func (m *mark) Write(held settings.HeldAccess) error {
	m.asked = append(m.asked, "write")
	m.reached("write")
	if m.write == nil {
		m.held = held
	}
	return m.write
}

func (m *mark) Remove() error {
	m.asked = append(m.asked, "remove")
	m.reached("remove")
	if m.remove == nil {
		m.held = settings.HeldAccess{}
	}
	return m.remove
}

func (w *world) reached(point string) {
	if run := w.on[point]; run != nil {
		delete(w.on, point)
		run()
	}
}

// latches makes a channel that closes when the writer is marked lost.
func (w *world) latches() <-chan struct{} {
	latched := make(chan struct{})
	var once sync.Once
	w.onFence = func() { once.Do(func() { close(latched) }) }
	return latched
}

func (w *world) Load() (*document.Object, error) {
	w.reached("load")
	if w.loads > 0 {
		w.loads--
		return nil, errPort
	}
	return w.file, nil
}

func (w *world) Approved(context.Context) (bool, error) { return w.approved, w.history }

func (w *world) StopRestricted(context.Context) (bool, error) { return w.restricted, nil }

func (w *world) Save(next *document.Object, fence repo.DocumentFence) (bool, error) {
	defer w.reached("saved")
	for _, ask := range []func() error{fence.BeforeWrite, fence.BeforePublication} {
		if ask != nil {
			if err := ask(); err != nil {
				return false, err
			}
		}
	}
	if w.save != nil {
		return false, w.save
	}
	w.asked = append(w.asked, "save")
	if !w.stays {
		w.file = next
	}
	return true, w.submit
}

func (w *world) SaveConditional(expected, next *document.Object, fence repo.DocumentFence) repo.DocumentWrite {
	if !document.Same(expected, w.file) {
		return repo.DocumentWrite{Publication: settings.DocumentNotWritten}
	}
	attempted, err := w.Save(next, fence)
	switch {
	case err == nil:
		return repo.DocumentWrite{Publication: settings.DocumentCommitted, Document: next}
	case !attempted:
		return repo.DocumentWrite{Publication: settings.DocumentNotWritten}
	}
	return repo.DocumentWrite{Publication: settings.DocumentUnknown}
}

func (w *world) Fence() {
	w.fenced.Store(true)
	if w.onFence != nil {
		w.onFence()
	}
}

func (w *world) Amend(_ context.Context, d *document.Object, measured *settings.Controls) (bool, error) {
	w.asked = append(w.asked, "amend")
	w.published, w.carried = d, measured
	return !w.gone, errors.Join(w.publish, w.amend)
}

func (w *world) Room() error {
	w.reached("room")
	return w.full
}

func (w *world) Withdraw(ctx context.Context) (peer.DocumentPublisher, error) {
	// A serving call given an ended context does nothing.
	if err := ctx.Err(); err != nil {
		w.asked = append(w.asked, "abandoned")
		return nil, err
	}
	_, w.bounded = ctx.Deadline()
	w.reached("withdraw")
	w.served = false
	w.asked = append(w.asked, "withdraw")
	if w.withdraw != nil {
		return nil, w.withdraw
	}
	return w, nil
}

// Hold stops serving in memory alone, so nothing that fails a withdrawal fails
// it unless a test says so.
func (w *world) Hold(context.Context) error {
	w.asked = append(w.asked, "hold")
	if w.hold != nil {
		return w.hold
	}
	w.served = false
	return nil
}

// Served names each publication by the order it was made in.
func (w *world) Served() settings.Served {
	if !w.served {
		return settings.Served{Kind: settings.ServedNone}
	}
	return settings.Served{Kind: settings.ServedGranted, Publication: &connector.Publication{Fence: strconv.Itoa(w.publications)}}
}

func (w *world) Publish(_ context.Context, d *document.Object, measured *settings.Controls) (bool, error) {
	w.publications++
	w.asked = append(w.asked, "publish")
	w.published, w.carried = d, measured
	w.served = w.publish == nil && !w.gone
	return w.served, w.publish
}

func (w *world) Changed(context.Context, *document.Object, *document.Object) (bool, error) {
	return w.moved, w.tasks
}

func (w *world) Ready(_ context.Context, revision uint64, _ any) bool {
	w.judged = revision
	return w.ready
}

func (w *world) Acquire(context.Context) (peer.DocumentLease, error) {
	if w.held {
		return nil, nil
	}
	w.asked = append(w.asked, "lease")
	return w, nil
}

func (w *world) Verify(context.Context) bool { return !w.invalid }

func (w *world) Release(ctx context.Context) {
	if ctx.Err() != nil {
		w.t.Error("a hold was released with a cancelled context")
	}
	w.reached("release")
	w.asked = append(w.asked, "release")
}

func (w *world) order() string {
	out := strings.Join(w.asked, " ")
	w.asked = nil
	return out
}

// verified is a document with one checked folder.
func verified(t *testing.T) *document.Object {
	t.Helper()
	first, err := document.Default(computerID)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := document.Decode([]byte(`{"workspaceId":"` + folderID + `","root":"/a","label":"A","access":"read","excludedPaths":[],"rootIdentity":{"device":"1","inode":"2"},"accessCheck":{"buildId":"` + strings.Repeat("c", 64) +
		`","computerGeneration":1,"verifiedAt":"2026-10-04T09:00:00.000Z","rootIdentity":{"device":"1","inode":"2"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	proof, err := document.Decode([]byte(`{"profile":"readonly-computer/1","configRevision":1,"workspaceId":"` + folderID +
		`","runtimeGeneration":"r","buildId":"` + strings.Repeat("c", 64) + `","protocol":"p","verifiedAt":"2026-10-04T09:00:00.000Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	d, err := document.Parse(first.With("computer.workspaces", []any{folder}).
		With("setup.computer.configured", true).With("setup.computer.reachable", "reachable").
		With("setup.computer.verified", proof).With("computer.commands", "workspace").With("computer.filePolicy", "approved-roots-v1"))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// open is an owner over a saved document, loaded and serving.
func open(t *testing.T, saved *document.Object) (*Service, *world) {
	t.Helper()
	return started(t, &world{t: t, file: saved})
}

// started is an owner over what the world holds, as the next start finds it.
func started(t *testing.T, w *world) (*Service, *world) {
	t.Helper()
	s := New(Dependencies{Documents: w, Held: &w.mark, Timers: systemTimers{}, History: w, Stops: w, Tasks: w, Models: w, Leases: w, Delivery: true, NewID: func() string { return computerID },
		WithTimeout: context.WithTimeout, Hold: (&holds{}).Hold, Now: func() time.Time { return w.now }})
	answer(t)(s.Initialize(context.Background(), InitializeCommand{}))
	if result, err := s.Attach(context.Background(), AttachCommand{Authority: w}); err != nil || result.Status != Done {
		t.Fatal(result, err)
	}
	w.asked = nil
	return s, w
}

// answer refuses a method that answers with an error.
func answer(t *testing.T) func(any, error) {
	return func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func change(t *testing.T, s *Service, command ChangeCommand) Outcome {
	t.Helper()
	result, err := s.Change(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	return result.Outcome
}

// owned is change made by the owner.
func owned(t *testing.T, s *Service, command ChangeCommand) Outcome {
	t.Helper()
	result, err := s.Change(ByOwner(context.Background()), command)
	if err != nil {
		t.Fatal(err)
	}
	return result.Outcome
}

// narrow moves the approval: it excludes a path of the checked folder.
func narrow(d *document.Object) (*document.Object, error) {
	folder, _ := d.List("computer.workspaces")[0].(*document.Object)
	return d.With("revision", d.Count("revision")+1).With("computer.workspaces", []any{folder.With("excludedPaths", []any{"/a/b"})}), nil
}

func outcome(t *testing.T, got Outcome, status Status, code string) {
	t.Helper()
	if got.Status != status || got.Code != code {
		t.Fatalf("status %d %q, want %d %q", got.Status, got.Code, status, code)
	}
}

func TestAttachOnceAndShowWhyNothingIsShown(t *testing.T) {
	s := New(Dependencies{Documents: &world{}, History: &world{}})
	shown, err := s.Snapshot(context.Background(), SnapshotQuery{})
	if err != nil || shown.Document != nil || shown.Error != "SETTINGS_READ_FAILED" {
		t.Fatal(shown, err)
	}
	s, w := open(t, verified(t))
	result, err := s.Attach(context.Background(), AttachCommand{Authority: w})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, result.Outcome, Refused, "COMPUTER_AUTHORITY_ALREADY_BOUND")
	if shown, err = s.Snapshot(context.Background(), SnapshotQuery{}); err != nil || shown.Document.Text("computer.computerId") != computerID {
		t.Fatal(err)
	}
}

// What the owner hands out is a value: writing into it changes nothing held.
func TestNoConsumerCanWriteIntoTheHeldDocument(t *testing.T) {
	saved, err := document.Parse(verified(t).With("tasks", []any{[]any{"kept"}}))
	if err != nil {
		t.Fatal(err)
	}
	s, w := open(t, saved)
	held := string(document.Compact(w.file))
	shown, err := s.Snapshot(context.Background(), SnapshotQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, given := range []*document.Object{shown.Document, change(t, s, ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) {
		return d, nil
	}}).Document} {
		folders := given.List("computer.workspaces")
		folders[0] = document.New()
		given.Keys()[0] = "written"
		member, _ := given.At("computer").Member("workspaces")
		member.([]any)[0] = nil
		tasks := given.Get("tasks").([]any)
		tasks[0].([]any)[0] = "written"
	}
	after, err := s.Snapshot(context.Background(), SnapshotQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if string(document.Compact(after.Document)) != held || string(document.Compact(w.file)) != held {
		t.Fatalf("%s", document.Compact(after.Document))
	}
}
