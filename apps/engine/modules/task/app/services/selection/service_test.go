package selection

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Controlled ports only: no files, provider, client or native resource.

type readerFunc func(context.Context, bool) (*codex.SelectedThread, error)

func (f readerFunc) ReadSelected(ctx context.Context, include bool) (*codex.SelectedThread, error) {
	return f(ctx, include)
}

type fakeSource struct {
	reader          client.SelectedReader
	unattempted     bool
	err, closeErr   error
	selecting       func()
	selects, closes atomic.Int32
	scratch         store.SelectedScratch
}

func (s *fakeSource) Select(_ context.Context, scratch store.SelectedScratch) (capability.SelectedSelection, error) {
	s.selects.Add(1)
	s.scratch = scratch
	if s.selecting != nil {
		s.selecting()
	}
	return capability.SelectedSelection{Reader: s.reader, Unattempted: s.unattempted}, s.err
}

func (s *fakeSource) Close(context.Context) error {
	s.closes.Add(1)
	return s.closeErr
}

type fakeDirectory struct {
	err, closeErr error
	opens, closes atomic.Int32
	joins         store.SelectedJoins
	budget        context.Context
	released      chan struct{}
}

func (d *fakeDirectory) Open(context.Context) (store.SelectedScratch, error) {
	d.opens.Add(1)
	return store.SelectedScratch{Path: "/app/tmp/selected"}, d.err
}

func (d *fakeDirectory) Close(ctx context.Context, joins store.SelectedJoins) error {
	d.closes.Add(1)
	d.joins, d.budget = joins, ctx
	close(d.released)
	return d.closeErr
}

type fakeProfiles struct {
	source           *fakeSource
	err              error
	entered, release chan struct{}
	lifetime         context.Context
	opens            atomic.Int32
}

func (p *fakeProfiles) OpenSelected(ctx context.Context) (capability.SelectedSource, error) {
	p.opens.Add(1)
	p.lifetime = ctx
	if p.entered != nil {
		close(p.entered)
		<-p.release
	}
	if p.source == nil {
		return nil, p.err
	}
	return p.source, p.err
}

func dependencies(directory store.SelectedDirectory, profiles capability.SelectedProfiles) Dependencies {
	return Dependencies{Scratch: directory, Profiles: profiles, Gate: &sync.Mutex{}, AfterFunc: context.AfterFunc, WithTimeout: context.WithTimeout, Now: time.Now}
}

type fixture struct {
	source    *fakeSource
	directory *fakeDirectory
	profiles  *fakeProfiles
	service   *Service
	unblock   sync.Once
}

func observed(_ context.Context, include bool) (*codex.SelectedThread, error) {
	thread := &codex.SelectedThread{Lifecycle: task.Completed, Source: "stored"}
	if include {
		thread.Text = "retained"
	}
	return thread, nil
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{source: &fakeSource{reader: readerFunc(observed)}, directory: &fakeDirectory{released: make(chan struct{})}}
	f.profiles = &fakeProfiles{source: f.source}
	f.service = New(context.Background(), dependencies(f.directory, f.profiles))
	t.Cleanup(func() {
		f.release()
		_, _ = f.close()
	})
	return f
}

// block holds the original opening until release.
func (f *fixture) block() {
	f.profiles.entered, f.profiles.release = make(chan struct{}), make(chan struct{})
}

func (f *fixture) release() {
	f.unblock.Do(func() {
		if f.profiles.release != nil {
			close(f.profiles.release)
		}
	})
}

func (f *fixture) read(ctx context.Context) (*ReadResult, error) {
	return f.service.Read(ctx, ReadQuery{IncludeResult: true})
}

func (f *fixture) close() (*CloseResult, error) {
	return f.service.Close(context.Background(), CloseCommand{})
}

func refused(t *testing.T, out *ReadResult, err, want error) {
	t.Helper()
	if out != nil || !errors.Is(err, want) {
		t.Fatalf("expected no result and %v, got %+v, %v", want, out, err)
	}
}

func await(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("original did not reach its expected boundary")
	}
}

func TestNewOpensNothingAndFollowsTheComposingLifetime(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	f := newFixture(t)
	f.service = New(parent, dependencies(f.directory, f.profiles))
	if f.profiles.opens.Load() != 0 || f.directory.opens.Load() != 0 {
		t.Fatal("construction opened a resource")
	}
	cancel()
	out, err := f.read(context.Background())
	refused(t, out, err, task.ErrUnavailable)
	if f.profiles.opens.Load() != 0 {
		t.Fatal("ended lifetime opened a resource")
	}
}

func TestCurrentIsTheReadOfAnOpenRuntime(t *testing.T) {
	type runtime struct {
		closed bool
		read   *Service
	}
	service := &Service{}
	state := func(r *runtime) (bool, *Service) { return r.closed, r.read }
	for name, c := range map[string]struct {
		runtime *runtime
		want    *Service
	}{
		"open": {&runtime{read: service}, service}, "closed": {&runtime{closed: true, read: service}, nil},
		"without a read": {&runtime{}, nil}, "absent": {nil, nil},
	} {
		if got := Current(c.runtime, state); got != c.want {
			t.Error(name, got)
		}
	}
}

type grant struct{ generation int }

// fenceFixture is a publication, a lease and a reader, logging every ask.
type fenceFixture struct {
	calls     []string
	published peer.SelectedPublication
	ownerErr  error
	leaseErr  error
	answer    *codex.SelectedThread
	readErr   error
	during    func()
}

func newFenceFixture() *fenceFixture {
	binding := task.Binding{Provider: task.Codex, HostID: "published", Model: "model"}
	reference := task.Reference{ThreadID: "thread", TurnID: "turn"}
	sealed := binding
	sealed.HostID = "codex"
	return &fenceFixture{
		published: peer.SelectedPublication{Authority: grant{1}, Binding: binding, Reference: reference},
		answer:    &codex.SelectedThread{Binding: sealed, Reference: reference, Lifecycle: task.Completed, ResultEvidence: "provider_history"},
	}
}

func (f *fenceFixture) owner(context.Context) (peer.SelectedPublication, error) {
	f.calls = append(f.calls, "owner")
	return f.published, f.ownerErr
}

func (f *fenceFixture) ReadSelected(context.Context, bool) (*codex.SelectedThread, error) {
	f.calls = append(f.calls, "read")
	if f.during != nil {
		f.during()
	}
	return f.answer, f.readErr
}

func (f *fenceFixture) lease() peer.SelectedLease {
	return peer.SelectedLease{Current: func(context.Context) error {
		f.calls = append(f.calls, "lease")
		return f.leaseErr
	}}
}

func (f *fenceFixture) seal(t *testing.T) *fence {
	t.Helper()
	fence, err := seal(context.Background(), "codex", f, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	return fence
}

func TestSealTakesOnlyTheCodexSlotWithAReader(t *testing.T) {
	f := newFenceFixture()
	ctx := context.Background()
	for name, seal := range map[string]func() (*fence, error){
		"slot":   func() (*fence, error) { return seal(ctx, "claude", f, f.owner) },
		"reader": func() (*fence, error) { return seal(ctx, "codex", nil, f.owner) },
	} {
		if fence, err := seal(); fence != nil || err != task.ErrUnavailable || f.calls != nil {
			t.Fatal(name, fence, err, f.calls)
		}
	}
	f.ownerErr = errors.New("withdrawn")
	if fence, err := seal(ctx, "codex", f, f.owner); fence != nil || err != f.ownerErr {
		t.Fatal(fence, err)
	}
	f.ownerErr = nil
	sealed := f.seal(t).Published()
	if sealed.Binding.HostID != "codex" || sealed.Binding.Model != "model" || sealed.Authority != f.published.Authority || sealed.Reference != f.published.Reference {
		t.Fatal(sealed)
	}
}

func TestFenceReadsOnceBetweenTwoChecks(t *testing.T) {
	f := newFenceFixture()
	fence := f.seal(t)
	out, err := fence.Read(context.Background(), f.lease(), false)
	if err != nil || out != f.answer {
		t.Fatal(out, err)
	}
	if want := []string{"owner", "lease", "read", "owner", "lease"}; !slices.Equal(f.calls, want) {
		t.Fatal("order", f.calls)
	}
}

func TestFenceRefusesAChangedOwnerOrLapsedLease(t *testing.T) {
	changes := map[string]func(*fenceFixture){
		"grant":     func(f *fenceFixture) { f.published.Authority = grant{2} },
		"reference": func(f *fenceFixture) { f.published.Reference.TurnID = "another" },
		"owner":     func(f *fenceFixture) { f.ownerErr = errors.New("withdrawn") },
		"lease":     func(f *fenceFixture) { f.leaseErr = errors.New("lapsed") },
	}
	for name, change := range changes {
		f := newFenceFixture()
		fence := f.seal(t)
		change(f)
		if out, err := fence.Read(context.Background(), f.lease(), false); out != nil || err != task.ErrUnavailable || slices.Contains(f.calls, "read") {
			t.Fatal("before", name, out, err, f.calls)
		}
		f = newFenceFixture()
		fence = f.seal(t)
		f.during = func() { change(f) }
		if out, err := fence.Read(context.Background(), f.lease(), false); out != nil || err != task.ErrUnavailable || !slices.Contains(f.calls, "read") {
			t.Fatal("during", name, out, err, f.calls)
		}
		// The reader's own failure is reported as it is, unchecked.
		f.calls, f.ownerErr, f.leaseErr, f.during = nil, nil, nil, nil
		f.published, f.readErr = newFenceFixture().published, task.ErrState
		f.during = func() { change(f) }
		if out, err := fence.Read(context.Background(), f.lease(), false); out != nil || err != task.ErrState {
			t.Fatal("failed", name, out, err)
		}
	}
}

func TestFenceProvesNothingFromAnInconsistentAnswer(t *testing.T) {
	for name, change := range map[string]func(*codex.SelectedThread){
		"host":             func(v *codex.SelectedThread) { v.Binding.HostID = "published" },
		"binding":          func(v *codex.SelectedThread) { v.Binding.Model = "another" },
		"thread":           func(v *codex.SelectedThread) { v.Reference.ThreadID = "another" },
		"session":          func(v *codex.SelectedThread) { v.Reference.SessionID = "session" },
		"invocation":       func(v *codex.SelectedThread) { v.Reference.InvocationID = "invocation" },
		"retained":         func(v *codex.SelectedThread) { v.Retained = true },
		"unasked-text":     func(v *codex.SelectedThread) { v.Text = "result" },
		"running-text":     func(v *codex.SelectedThread) { v.Lifecycle, v.ResultEvidence, v.Text = task.Running, "", "result" },
		"running-evidence": func(v *codex.SelectedThread) { v.Lifecycle = task.Running },
		"evidence":         func(v *codex.SelectedThread) { v.ResultEvidence = "retained" },
	} {
		f := newFenceFixture()
		fence := f.seal(t)
		change(f.answer)
		include := name == "running-text"
		if out, err := fence.Read(context.Background(), f.lease(), include); out != nil || err != task.ErrUnknown {
			t.Fatal(name, out, err)
		}
	}
	f := newFenceFixture()
	fence := f.seal(t)
	f.answer.Text = "result"
	if out, err := fence.Read(context.Background(), f.lease(), true); err != nil || out.Text != "result" {
		t.Fatal("asked result refused", out, err)
	}
	f.answer.Lifecycle, f.answer.ResultEvidence, f.answer.Text = task.Running, "", ""
	if out, err := fence.Read(context.Background(), f.lease(), true); err != nil || out == nil {
		t.Fatal("running answer refused", out, err)
	}
	f.answer = nil
	if out, err := fence.Read(context.Background(), f.lease(), false); out != nil || err != task.ErrUnknown {
		t.Fatal("absent answer settled", out, err)
	}
}

func TestAHostReadOpensASlotOnlyWhereItCanBeSealed(t *testing.T) {
	f := newFenceFixture()
	var absent *HostRead
	for name, read := range map[string]*HostRead{"absent": absent, "other host": {HostID: "other", Reader: f}, "no reader": {HostID: "codex"}} {
		if slot := read.Open(context.Background(), SlotDependencies{Owner: f.owner}); slot != nil {
			t.Fatal(name, slot)
		}
	}
	read := &HostRead{HostID: "codex", Reader: f}
	slot := read.Open(context.Background(), SlotDependencies{Owner: f.owner})
	want := f.published
	want.Binding.HostID = "codex"
	f.published.Reference.TurnID = "later"
	if slot == nil || slot.Published() != want {
		t.Fatal("not sealed to the publication of its opening", slot)
	}
	f.ownerErr = task.ErrUnavailable
	if slot := read.Open(context.Background(), SlotDependencies{Owner: f.owner}); slot != nil {
		t.Fatal("unpublished", slot)
	}
}

func TestOneLeaseNarrowsOneRead(t *testing.T) {
	f := newFenceFixture()
	deadline := time.Now().Add(time.Hour)
	var refused error
	var bounded []time.Time
	ended := 0
	slot := (&HostRead{HostID: "codex", Reader: f}).Open(context.Background(), SlotDependencies{Owner: f.owner,
		Lease: func(context.Context) (time.Time, func(context.Context) error, error) {
			f.calls = append(f.calls, "lease")
			return deadline, func(context.Context) error { f.calls = append(f.calls, "current"); return f.leaseErr }, refused
		},
		WithDeadline: func(ctx context.Context, at time.Time) (context.Context, context.CancelFunc) {
			bounded = append(bounded, at)
			return ctx, func() { ended++ }
		}})
	f.calls = nil
	out, err := slot.Read(context.Background(), ReadQuery{})
	if err != nil || out.Thread != *f.answer || !slices.Equal(f.calls, []string{"lease", "owner", "current", "read", "owner", "current"}) || !slices.Equal(bounded, []time.Time{deadline}) || ended != 1 {
		t.Fatal(out, err, f.calls, bounded, ended)
	}
	f.answer = nil
	if out, err := slot.Read(context.Background(), ReadQuery{}); out != nil || err != task.ErrUnknown {
		t.Fatal(out, err)
	}
	// Whatever a lease fails with, nothing was read.
	f.calls, refused = nil, errors.Join(task.ErrUnknown, errors.New("private"))
	if out, err := slot.Read(context.Background(), ReadQuery{}); out != nil || err != task.ErrUnavailable || !slices.Equal(f.calls, []string{"lease"}) {
		t.Fatal(out, err, f.calls)
	}
}
