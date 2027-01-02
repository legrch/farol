package read

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

const id = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"

var (
	ctx     = context.Background()
	receipt = peerport.ReadReceipt{
		TaskID:      id,
		OperationID: "admission",
	}
	capture = selection.Capture{Selection: selection.Selection{ModelID: "model"}}
	running = read.Turn{
		HandleID: "handle",
		Binding:  turn.TurnBinding{TurnID: "turn"},
	}
	until   = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	errLost = errors.New("lost")
	no      = failure.New(failure.Refused, "read_intent_no")
)

// slot is the preview's slot as the capability keeps it.
type slot struct {
	held *capabilityport.Preview
	busy bool
}

func (s *slot) Take() (*capabilityport.Preview, error) {
	if s.busy {
		return nil, domain.ErrPreviewBusy
	}
	s.busy = true
	return s.held, nil
}

func (s *slot) Release(held *capabilityport.Preview) { s.held, s.busy = held, false }

// world is every port of one Service. Each call is said, and fails with the
// error set for it.
type world struct {
	t       *testing.T
	said    []string
	fail    map[string]error
	busy    bool
	file    peerport.ReadFile
	shown   string
	wrong   bool
	unseen  bool
	over    task.Verdict
	now     uint64
	slow    uint64
	ids     int
	during  map[string]func()
	service *Service
}

func (w *world) say(what string) error {
	w.said = append(w.said, what)
	if during := w.during[what]; during != nil {
		during()
	}
	return w.fail[what]
}

func (w *world) heard(want ...string) {
	w.t.Helper()
	if !slices.Equal(w.said, want) {
		w.t.Fatalf("said %q, want %q", w.said, want)
	}
	w.said = nil
}

func (w *world) Admit(_ context.Context, a peerport.ReadAdmission) (peerport.ReadReceipt, error) {
	if a.OperationID != "envelope" || a.TaskID != id || a.Workspace != "w" || a.Digest != "digest" {
		w.t.Error(a)
	}
	return receipt, w.say("admit")
}
func (w *world) Read(_ context.Context, r peerport.ReadReceipt, folder, path string) (peerport.ReadFile, error) {
	if r != receipt || folder != "w" || path != "note.md" {
		w.t.Error(r, folder, path)
	}
	return w.file, w.say("read")
}
func (w *world) Approve(_ context.Context, action string, r peerport.ReadReceipt, principal string, seen approval.AccountObservation) error {
	if action != "approval" || r != receipt || principal != "key" || seen.PrincipalKey != "key" {
		w.t.Error(action, r, principal, seen)
	}
	return w.say("approve")
}
func (w *world) Resolve(_ context.Context, action string, r peerport.ReadReceipt, digest [32]byte, choose func(string) (selection.Capture, error)) (selection.Capture, error) {
	if action == "send" || r != receipt || digest != [32]byte{7} {
		w.t.Error(action, r, digest)
	}
	if err := w.say("resolve"); err != nil {
		return selection.Capture{}, err
	}
	chosen, err := choose("key")
	if err != nil {
		return selection.Capture{}, failure.Wrap(failure.Refused, "read_intent_selection_invalid", err)
	}
	return chosen, nil
}
func (w *world) Promote(_ context.Context, action string, r peerport.ReadReceipt, c selection.Capture, prompt string) (read.Turn, bool, error) {
	if action != "send" || r != receipt || c != capture || prompt == "" {
		w.t.Error(action, r, c, prompt)
	}
	w.now += w.slow
	return running, w.busy, w.say("promote")
}
func (w *world) Withdraw(_ context.Context, action string, r peerport.ReadReceipt) error {
	if action == "" || r != receipt {
		w.t.Error(action, r)
	}
	return w.say("withdraw")
}

// held is the owner of the prepared task.
type held struct {
	// The task's other methods are not the read-only operation's to ask.
	capabilityport.Prepared
	*world
}

func (h held) Prepare(_ context.Context, named, shown string, kind operation.Kind, workspace string, facts task.Facts, paths []string) (time.Time, []task.File, error) {
	if named != id || shown != h.shown || kind != operation.Readonly || workspace != "w" || facts.Build != "then" || paths != nil {
		h.t.Error(named, shown, kind, workspace, facts, paths)
	}
	return until, nil, h.say("hold")
}
func (h held) Current(_ context.Context, kind operation.Kind, workspace, named, shown string, facts task.Facts) (string, task.Verdict, error) {
	if kind != operation.Readonly || workspace != "" || named != id || shown != id || facts.Build != "now" {
		h.t.Error(kind, workspace, named, shown, facts)
	}
	return "", h.over, h.say("judge")
}
func (h held) Cancel(_ context.Context, named string, keepRecord bool) (*capabilityport.PreparedCancellation, error) {
	if !keepRecord {
		h.t.Error(named, keepRecord)
	}
	return nil, h.say("forget")
}

type models struct {
	*world
}

func (m models) Resolve(policy selection.TaskPolicy, _ selection.ModelRequest, _ []selection.BrowserProfile, account string) (*selection.Capture, error) {
	if policy.DefaultHarness != "harness" || account != "key" {
		m.t.Error(policy, account)
	}
	chosen := selection.Capture(capture)
	return &chosen, m.say("choose")
}

type sending struct {
	*world
}

func (s sending) Send(_ context.Context, handle string) (bool, error) {
	if handle != "handle" {
		s.t.Error(handle)
	}
	err := s.say("send")
	return err == nil, err
}

func (w *world) NowMillis() uint64 { return w.now }

func (w *world) parts() Deps {
	return Deps{
		Previews: &slot{},
		Tasks:    held{world: w},
		Intents:  w,
		Models:   models{w},
		Sender:   sending{w},
		Clock:    w,
		NewID:    func() (string, error) { w.ids++; return "id-" + strconv.Itoa(w.ids), w.fail["id"] },
	}
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{
		t:      t,
		fail:   map[string]error{},
		during: map[string]func(){},
		file: peerport.ReadFile{
			Text:  "text",
			Bytes: 4,
		},
	}
	service, err := New(w.parts())
	if err != nil {
		t.Fatal(err)
	}
	w.service = service
	return w
}

func (w *world) prepare() (*PrepareResult, error) {
	return w.service.Prepare(ctx, PrepareCommand{
		OperationID: "envelope",
		ID:          id,
		Shown:       w.shown,
		SessionID:   "session",
		TurnID:      "turn",
		Workspace:   "w",
		Label:       "Work",
		Path:        "note.md",
		Digest:      "digest",
		Facts:       task.Facts{Build: "then"},
	})
}

func (w *world) approve() error {
	_, err := w.service.Approve(ctx, ApproveCommand{
		OperationID:  "approval",
		ID:           id,
		PrincipalKey: "key",
		Seen:         approval.AccountObservation{PrincipalKey: "key"},
	})
	return err
}

func (w *world) submit(saved bool) (*SubmitResult, error) {
	return Submissions{Service: w.service}.For(func(selection.Capture) bool { return !w.wrong }).Submit(ctx, SubmitCommand{
		OperationID: "send",
		ID:          id,
		Facts:       task.Facts{Build: "now"},
		Saved:       saved,
		Confirmed:   !w.unseen,
		Digest:      [32]byte{7},
		Policy:      selection.TaskPolicy{DefaultHarness: "harness"},
	})
}

// previewed is a world with a preview, and approved one with its account too.
func previewed(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	if _, err := w.prepare(); err != nil {
		t.Fatal(err)
	}
	w.heard("admit", "read", "hold")
	return w
}

func approved(t *testing.T) *world {
	t.Helper()
	w := previewed(t)
	if err := w.approve(); err != nil {
		t.Fatal(err)
	}
	w.heard("approve")
	return w
}

func TestAServiceNeedsAllItsPorts(t *testing.T) {
	for name, drop := range map[string]func(*Deps){
		"previews": func(d *Deps) { d.Previews = nil },
		"tasks":    func(d *Deps) { d.Tasks = nil },
		"intents":  func(d *Deps) { d.Intents = nil },
		"models":   func(d *Deps) { d.Models = nil },
		"sender":   func(d *Deps) { d.Sender = nil },
		"clock":    func(d *Deps) { d.Clock = nil },
		"ids":      func(d *Deps) { d.NewID = nil },
	} {
		parts := (&world{t: t}).parts()
		drop(&parts)
		if service, err := New(parts); service != nil || !errors.Is(err, errDependencies) {
			t.Error(name, err)
		}
	}
}

// The reader that brings a second command also brings the page's answers to the
// first, so the second one never waits.
func TestACommandDuringAnotherIsRefusedAtOnce(t *testing.T) {
	w := approved(t)
	w.during["promote"] = func() {
		if _, err := w.prepare(); err != domain.ErrPreviewBusy {
			t.Error("prepare", err)
		}
		if err := w.approve(); err != domain.ErrPreviewBusy {
			t.Error("approve", err)
		}
		if out, err := w.service.Discard(ctx, DiscardCommand{ID: id}); err != nil || *out != (DiscardResult{
			ID:   id,
			Next: "again",
			Code: domain.ErrPreviewBusy.Code(),
		}) {
			t.Error("discard", out, err)
		}
		if _, err := w.submit(true); err != domain.ErrPreviewBusy {
			t.Error("submit", err)
		}
	}
	if out, err := w.submit(true); err != nil || out.Started == nil {
		t.Fatal(out, err)
	}
	w.heard("judge", "resolve", "choose", "promote", "send")
}
