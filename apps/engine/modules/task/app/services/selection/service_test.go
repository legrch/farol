package selection

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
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
