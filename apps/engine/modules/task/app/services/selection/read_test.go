package selection

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestReadOpensLazilyOnceAndRetainsTheOriginals(t *testing.T) {
	f := newFixture(t)
	const callers = 8
	done := make(chan error, callers)
	for i := 0; i < callers; i++ {
		go func() {
			out, err := f.read(context.Background())
			if err == nil && (out == nil || out.Thread.Text != "retained") {
				err = errors.New("result opt-in was lost")
			}
			done <- err
		}()
	}
	for i := 0; i < callers; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	out, err := f.service.Read(context.Background(), ReadQuery{})
	if err != nil || out == nil || out.Thread.Text != "" {
		t.Fatal("result was disclosed without opt-in", out, err)
	}
	if f.profiles.opens.Load() != 1 || f.directory.opens.Load() != 1 || f.source.selects.Load() != 1 || f.source.scratch.Path != "/app/tmp/selected" {
		t.Fatal("lazy owner replaced an original")
	}
}

func TestReadRefusesBeforeAnyOpening(t *testing.T) {
	f := newFixture(t)
	out, err := f.service.Read(nil, ReadQuery{}) //nolint:staticcheck // the refusal under test
	refused(t, out, err, task.ErrInvalid)
	var unselected *Service
	out, err = unselected.Read(context.Background(), ReadQuery{})
	refused(t, out, err, task.ErrUnavailable)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	out, err = f.read(cancelled)
	refused(t, out, err, task.ErrUnavailable)
	if f.profiles.opens.Load() != 0 {
		t.Fatal("refused read opened a resource")
	}
}

func TestReadOpeningFailureIsStickyAndOriginalsAreRetained(t *testing.T) {
	for _, stage := range []string{"opening", "opening-without-source", "no-source", "scratch", "selection", "no-reader"} {
		t.Run(stage, func(t *testing.T) {
			f := newFixture(t)
			want := task.ErrUnknown
			switch stage {
			case "opening":
				f.profiles.err = task.ErrUnknown
			case "opening-without-source":
				f.profiles.err, f.profiles.source = task.ErrUnknown, nil
			case "no-source":
				want, f.profiles.source = task.ErrUnavailable, nil
			case "scratch":
				f.directory.err = task.ErrUnknown
			case "selection":
				f.source.err = task.ErrUnknown
			case "no-reader":
				want, f.source.reader = task.ErrUnavailable, nil
			}
			for i := 0; i < 2; i++ {
				out, err := f.read(context.Background())
				refused(t, out, err, want)
			}
			scratched := stage == "scratch" || stage == "selection" || stage == "no-reader"
			selected := stage == "selection" || stage == "no-reader"
			if f.profiles.opens.Load() != 1 || (f.directory.opens.Load() == 1) != scratched || (f.source.selects.Load() == 1) != selected {
				t.Fatal("failed opening was retried or continued past the failure")
			}
			_, err := f.close()
			if stage == "no-reader" && err != nil {
				t.Fatal(err)
			}
			if stage != "no-reader" && !errors.Is(err, want) {
				t.Fatal("cleanup lost the opening failure", err)
			}
			retained := f.profiles.source != nil
			if (f.source.closes.Load() == 1) != retained || f.directory.closes.Load() != 1 {
				t.Fatal("cleanup lost the original source")
			}
		})
	}
}

func TestReadReturnsTheReaderAnswerUnchanged(t *testing.T) {
	f := newFixture(t)
	failure := errors.New("reader refusal")
	f.source.reader = readerFunc(func(context.Context, bool) (*client.SelectedThread, error) { return nil, failure })
	if out, err := f.read(context.Background()); out != nil || err != failure {
		t.Fatal("reader failure was replaced", out, err)
	}
	g := newFixture(t)
	g.source.reader = readerFunc(func(context.Context, bool) (*client.SelectedThread, error) { return nil, nil })
	if out, err := g.read(context.Background()); out != nil || err != nil {
		t.Fatal("an empty answer became data or a refusal", out, err)
	}
}

func TestReadNeverDisclosesAfterCancellation(t *testing.T) {
	for _, kind := range []string{"caller", "lifetime", "close"} {
		t.Run(kind, func(t *testing.T) {
			parent, cancelParent := context.WithCancel(context.Background())
			defer cancelParent()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			closed := make(chan error, 1)
			f := newFixture(t)
			f.service = New(parent, dependencies(f.directory, f.profiles))
			f.source.reader = readerFunc(func(context.Context, bool) (*client.SelectedThread, error) {
				switch kind {
				case "caller":
					cancel()
				case "lifetime":
					cancelParent()
				case "close":
					go func() { _, err := f.close(); closed <- err }()
					<-f.service.lifetime.Done()
				}
				// A provider that ignores cancellation and completes late.
				return &client.SelectedThread{Text: "late"}, nil
			})
			out, err := f.read(ctx)
			refused(t, out, err, task.ErrUnavailable)
			if kind == "close" {
				if err := <-closed; err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// Err records whether the closing fence is held by whoever consults the lifetime.
type fenceProbe struct {
	context.Context
	gate *sync.Mutex
	held *[]bool
}

func (p fenceProbe) Err() error {
	held := !p.gate.TryLock()
	if !held {
		p.gate.Unlock()
	}
	*p.held = append(*p.held, held)
	return nil
}

func TestReadClosingFenceCoversTheFinalDisclosureDecision(t *testing.T) {
	var held []bool
	consulted := 0
	f := newFixture(t)
	f.source.reader = readerFunc(func(context.Context, bool) (*client.SelectedThread, error) {
		consulted = len(held)
		return &client.SelectedThread{Text: "disclosed"}, nil
	})
	f.service.lifetime = fenceProbe{context.Background(), f.service.gate.(*sync.Mutex), &held}
	out, err := f.read(context.Background())
	if err != nil || out == nil || out.Thread.Text != "disclosed" {
		t.Fatal("open fence refused a current read", out, err)
	}
	if len(held) <= consulted || !held[len(held)-1] {
		t.Fatal("final disclosure decision ran outside the closing fence", held)
	}
}

func TestReadCallerCancellationWhileAwaitingTheOpening(t *testing.T) {
	f := newFixture(t)
	f.block()
	first := make(chan error, 1)
	go func() { _, err := f.read(context.Background()); first <- err }()
	await(t, f.profiles.entered)
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	out, err := f.read(ctx)
	refused(t, out, err, context.DeadlineExceeded)
	f.release()
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	f.service.gate.Lock()
	defer f.service.gate.Unlock()
	if f.service.handlers != 0 {
		t.Fatal("cancelled waiter remained a handler", f.service.handlers)
	}
}
