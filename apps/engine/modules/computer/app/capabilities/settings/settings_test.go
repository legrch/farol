package settings

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const (
	computerID = "00000000-0000-4000-8000-000000000001"
	folderID   = "00000000-0000-4000-8000-000000000002"
)

var errPort = errors.New("PORT_FAILURE")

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
func (m *markDisk) hangs(call string) (release func()) {
	gate := make(chan struct{})
	if m.hang == nil {
		m.hang = map[string]chan struct{}{}
	}
	m.hang[call] = gate
	return func() { close(gate) }
}

func (m *markDisk) reached(call string) {
	if gate := m.hang[call]; gate != nil {
		delete(m.hang, call)
		<-gate
	}
}

func (m *markDisk) ReadHeld() reduction.HeldAccess {
	m.reached("read")
	return m.held
}

func (m *markDisk) SaveHeld(held reduction.HeldAccess) error {
	m.asked = append(m.asked, "write")
	m.reached("write")
	if m.write == nil {
		m.held = held
	}
	return m.write
}

func (m *markDisk) DeleteHeld() error {
	m.asked = append(m.asked, "remove")
	m.reached("remove")
	if m.remove == nil {
		m.held = reduction.HeldAccess{}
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

func (w *world) LoadDocument() (*document.Object, error) {
	w.reached("load")
	if w.loads > 0 {
		w.loads--
		return nil, errPort
	}
	return w.file, nil
}

func (w *world) HasApproval(context.Context) (bool, error) { return w.approved, w.history }

func (w *world) StopRestricted(context.Context) (bool, error) { return w.restricted, nil }

func (w *world) SaveDocument(p repoport.SaveDocumentParams) (bool, error) {
	defer w.reached("saved")
	for _, ask := range []func() error{p.Fence.BeforeWrite, p.Fence.BeforePublication} {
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
		w.file = p.Document
	}
	return true, w.submit
}

func (w *world) ReplaceDocument(p repoport.ReplaceDocumentParams) repoport.DocumentWrite {
	if !document.Same(p.Expected, w.file) {
		return repoport.DocumentWrite{Written: document.NotWritten}
	}
	attempted, err := w.SaveDocument(repoport.SaveDocumentParams{
		Document: p.Next,
		Fence:    p.Fence,
	})
	switch {
	case err == nil:
		return repoport.DocumentWrite{
			Written:  document.Committed,
			Document: p.Next,
		}
	case !attempted:
		return repoport.DocumentWrite{Written: document.NotWritten}
	}
	return repoport.DocumentWrite{Written: document.Unknown}
}

func (w *world) FenceDocument() {
	w.fenced.Store(true)
	if w.onFence != nil {
		w.onFence()
	}
}

func (w *world) Amend(_ context.Context, params peerport.AmendParams) (bool, error) {
	d := params.Saved
	measured := params.Measured

	w.asked = append(w.asked, "amend")
	w.published, w.carried = d, measured
	return !w.gone, errors.Join(w.publish, w.amend)
}

func (w *world) CheckRoom() error {
	w.reached("room")
	return w.full
}

func (w *world) Withdraw(ctx context.Context) (peerport.DocumentPublisher, error) {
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
	return settings.Served{
		Kind:        settings.ServedGranted,
		Publication: &identity.Publication{Fence: strconv.Itoa(w.publications)},
	}
}

func (w *world) Publish(_ context.Context, params peerport.PublishParams) (bool, error) {
	d := params.Saved
	measured := params.Measured

	w.publications++
	w.asked = append(w.asked, "publish")
	w.published, w.carried = d, measured
	w.served = w.publish == nil && !w.gone
	return w.served, w.publish
}

func (w *world) Changed(context.Context, peerport.ChangedParams) (bool, error) {
	return w.moved, w.tasks
}

func (w *world) Acquire(context.Context) (peerport.DocumentLease, error) {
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

// owned is change made by the owner.
func owned(t *testing.T, s *Capability, command request.Change, also ...stated) Outcome {
	t.Helper()
	result := s.change(asOwner(context.Background()), command, beside(also))
	return result
}

func outcome(t *testing.T, got Outcome, status Status, code string) {
	t.Helper()
	if got.Status != status || got.Code != code {
		t.Fatalf("status %d %q, want %d %q", got.Status, got.Code, status, code)
	}
}

// first is a document with nothing set up.
func first(t *testing.T) *document.Object {
	t.Helper()
	d, err := document.Default(computerID)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// beside is what a test states beside a change, nothing where it states none.
func beside(also []stated) stated {
	if len(also) == 0 {
		return stated{}
	}
	return also[0]
}

type freshIDs func() string

func (f freshIDs) NewID() string {
	return f()
}
