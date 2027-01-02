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

func (s *slot) FindAndHold() (*capabilityport.Preview, error) {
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
func (w *world) Read(_ context.Context, params peerport.ReadParams) (peerport.ReadFile, error) {
	if params.Receipt != receipt || params.Workspace != "w" || params.Path != "note.md" {
		w.t.Error(params.Receipt, params.Workspace, params.Path)
	}
	return w.file, w.say("read")
}
func (w *world) Approve(_ context.Context, params peerport.ApproveParams) error {
	if params.Operation != "approval" || params.Receipt != receipt || params.Principal != "key" || params.Seen.PrincipalKey != "key" {
		w.t.Error(params.Operation, params.Receipt, params.Principal, params.Seen)
	}
	return w.say("approve")
}
func (w *world) Resolve(_ context.Context, params peerport.ResolveParams, choose func(string) (selection.Capture, error)) (selection.Capture, error) {
	if params.Operation == "send" || params.Receipt != receipt || params.Digest != [32]byte{7} {
		w.t.Error(params.Operation, params.Receipt, params.Digest)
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
func (w *world) Promote(_ context.Context, params peerport.PromoteParams) (*peerport.PromoteResult, error) {
	if params.Operation != "send" || params.Receipt != receipt || params.Capture != capture || params.Prompt == "" {
		w.t.Error(params.Operation, params.Receipt, params.Capture, params.Prompt)
	}
	w.now += w.slow
	return &peerport.PromoteResult{
		Turn: running,
		Busy: w.busy,
	}, w.say("promote")
}
func (w *world) Withdraw(_ context.Context, params peerport.WithdrawParams) error {
	if params.Operation == "" || params.Receipt != receipt {
		w.t.Error(params.Operation, params.Receipt)
	}
	return w.say("withdraw")
}

func (w *world) NewID() (string, error) {
	w.ids++
	return "id-" + strconv.Itoa(w.ids), w.fail["id"]
}

// held is the owner of the prepared task.
type held struct {
	// The task's other methods are not the read-only operation's to ask.
	capabilityport.Prepared
	*world
}

func (h held) Prepare(_ context.Context, params capabilityport.PrepareTaskParams) (*capabilityport.PrepareResult, error) {
	if params.ID != id || params.Shown != h.shown || params.Kind != operation.Readonly || params.Workspace != "w" || params.Facts.Build != "then" || params.Paths != nil {
		h.t.Error(params.ID, params.Shown, params.Kind, params.Workspace, params.Facts, params.Paths)
	}
	return &capabilityport.PrepareResult{
		Until: until,
		Files: nil,
	}, h.say("hold")
}
func (h held) Current(_ context.Context, params capabilityport.CurrentParams) (*capabilityport.CurrentResult, error) {
	if params.Kind != operation.Readonly || params.Workspace != "" || params.ID != id || params.Shown != id || params.Facts.Build != "now" {
		h.t.Error(params.Kind, params.Workspace, params.ID, params.Shown, params.Facts)
	}
	return &capabilityport.CurrentResult{
		Refusal: "",
		Verdict: h.over,
	}, h.say("judge")
}
func (h held) Cancel(_ context.Context, params capabilityport.CancelParams) (*capabilityport.PreparedCancellation, error) {
	if !params.KeepRecord {
		h.t.Error(params.ID, params.KeepRecord)
	}
	return nil, h.say("forget")
}

type models struct {
	*world
}

func (m models) Resolve(params capabilityport.ResolveParams) (*selection.Capture, error) {
	if params.Policy.DefaultHarness != "harness" || params.AccountID != "key" {
		m.t.Error(params.Policy, params.AccountID)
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
		IDs:      w,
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

func (w *world) prepare() (*PreparePreviewResult, error) {
	return w.service.PreparePreview(ctx, PreparePreviewCommand{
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
	return w.service.ApprovePreview(ctx, ApprovePreviewCommand{
		OperationID:  "approval",
		ID:           id,
		PrincipalKey: "key",
		Seen:         approval.AccountObservation{PrincipalKey: "key"},
	})
}

func (w *world) submit(saved bool) (*SubmitPreviewResult, error) {
	return Submissions{Service: w.service}.For(func(selection.Capture) bool { return !w.wrong }).SubmitPreview(ctx, SubmitPreviewCommand{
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
		"ids":      func(d *Deps) { d.IDs = nil },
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
		if out, err := w.service.DiscardPreview(ctx, DiscardPreviewCommand{ID: id}); err != nil || *out != (DiscardPreviewResult{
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
