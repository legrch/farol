package selection

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type grant struct{ generation int }

// fenceFixture is a publication, a lease and a reader, logging every ask.
type fenceFixture struct {
	calls     []string
	published peer.SelectedPublication
	ownerErr  error
	leaseErr  error
	answer    *client.SelectedThread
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
		answer:    &client.SelectedThread{Binding: sealed, Reference: reference, Lifecycle: task.Completed, ResultEvidence: "provider_history"},
	}
}

func (f *fenceFixture) owner(context.Context) (peer.SelectedPublication, error) {
	f.calls = append(f.calls, "owner")
	return f.published, f.ownerErr
}

func (f *fenceFixture) ReadSelected(context.Context, bool) (*client.SelectedThread, error) {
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

func (f *fenceFixture) seal(t *testing.T) *Fence {
	t.Helper()
	fence, err := Seal(context.Background(), "codex", f, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	return fence
}

func TestSealTakesOnlyTheCodexSlotWithAReader(t *testing.T) {
	f := newFenceFixture()
	ctx := context.Background()
	for name, seal := range map[string]func() (*Fence, error){
		"slot":   func() (*Fence, error) { return Seal(ctx, "claude", f, f.owner) },
		"reader": func() (*Fence, error) { return Seal(ctx, "codex", nil, f.owner) },
	} {
		if fence, err := seal(); fence != nil || err != task.ErrUnavailable || f.calls != nil {
			t.Fatal(name, fence, err, f.calls)
		}
	}
	f.ownerErr = errors.New("withdrawn")
	if fence, err := Seal(ctx, "codex", f, f.owner); fence != nil || err != f.ownerErr {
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
	for name, change := range map[string]func(*client.SelectedThread){
		"host":             func(v *client.SelectedThread) { v.Binding.HostID = "published" },
		"binding":          func(v *client.SelectedThread) { v.Binding.Model = "another" },
		"thread":           func(v *client.SelectedThread) { v.Reference.ThreadID = "another" },
		"session":          func(v *client.SelectedThread) { v.Reference.SessionID = "session" },
		"invocation":       func(v *client.SelectedThread) { v.Reference.InvocationID = "invocation" },
		"retained":         func(v *client.SelectedThread) { v.Retained = true },
		"unasked-text":     func(v *client.SelectedThread) { v.Text = "result" },
		"running-text":     func(v *client.SelectedThread) { v.Lifecycle, v.ResultEvidence, v.Text = task.Running, "", "result" },
		"running-evidence": func(v *client.SelectedThread) { v.Lifecycle = task.Running },
		"evidence":         func(v *client.SelectedThread) { v.ResultEvidence = "retained" },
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
