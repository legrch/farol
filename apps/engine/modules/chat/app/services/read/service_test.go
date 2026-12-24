package read

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	rules "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

const id = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"

var (
	ctx     = context.Background()
	receipt = peer.ReadReceipt{TaskID: id, OperationID: "admission"}
	capture = peer.ReadCapture{Selection: selection.Selection{ModelID: "model"}}
	turn    = peer.ReadTurn{HandleID: "handle", Binding: peer.ReadBinding{TurnID: "turn"}}
	until   = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	errLost = errors.New("lost")
	no      = failure.New(failure.Refused, "read_intent_no")
)

// world is every port of one Service. Each call is said, and fails with the
// error set for it.
type world struct {
	t       *testing.T
	said    []string
	fail    map[string]error
	busy    bool
	full    bool
	file    peer.ReadFile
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

func (w *world) Admit(_ context.Context, a peer.ReadAdmission) (peer.ReadReceipt, error) {
	if a.OperationID != "envelope" || a.TaskID != id || a.Workspace != "w" || a.Digest != "digest" {
		w.t.Error(a)
	}
	return receipt, w.say("admit")
}
func (w *world) Read(_ context.Context, r peer.ReadReceipt, folder, path string) (peer.ReadFile, error) {
	if r != receipt || folder != "w" || path != "note.md" {
		w.t.Error(r, folder, path)
	}
	return w.file, w.say("read")
}
func (w *world) Approve(_ context.Context, operation string, r peer.ReadReceipt, principal string, seen domainapproval.AccountObservation) error {
	if operation != "approval" || r != receipt || principal != "key" || seen.PrincipalKey != "key" {
		w.t.Error(operation, r, principal, seen)
	}
	return w.say("approve")
}
func (w *world) Resolve(_ context.Context, operation string, r peer.ReadReceipt, digest [32]byte, choose func(string) (peer.ReadCapture, error)) (peer.ReadCapture, error) {
	if operation == "send" || r != receipt || digest != [32]byte{7} {
		w.t.Error(operation, r, digest)
	}
	if err := w.say("resolve"); err != nil {
		return peer.ReadCapture{}, err
	}
	chosen, err := choose("key")
	if err != nil {
		return peer.ReadCapture{}, failure.Wrap(failure.Refused, "read_intent_selection_invalid", err)
	}
	return chosen, nil
}
func (w *world) Promote(_ context.Context, operation string, r peer.ReadReceipt, c peer.ReadCapture, prompt string) (peer.ReadTurn, bool, error) {
	if operation != "send" || r != receipt || c != capture || prompt == "" {
		w.t.Error(operation, r, c, prompt)
	}
	w.now += w.slow
	return turn, w.busy, w.say("promote")
}
func (w *world) Withdraw(_ context.Context, operation string, r peer.ReadReceipt) error {
	if operation == "" || r != receipt {
		w.t.Error(operation, r)
	}
	return w.say("withdraw")
}

// held is the owner of the prepared task.
type held struct{ *world }

func (h held) Prepare(_ context.Context, named, shown, workspace string, facts task.Facts) (time.Time, error) {
	if named != id || shown != "shown" || workspace != "w" || facts.Build != "then" {
		h.t.Error(named, shown, workspace, facts)
	}
	return until, h.say("hold")
}
func (h held) Judge(_ context.Context, named string, facts task.Facts) (task.Verdict, error) {
	if named != id || facts.Build != "now" {
		h.t.Error(named, facts)
	}
	return h.over, h.say("judge")
}
func (h held) Forget(context.Context, string) error { return h.say("forget") }

type models struct{ *world }

func (m models) Resolve(policy client.ModelPolicy, _ client.ModelRequest, _ []client.BrowserModelProfile, account string) (*client.ModelSelectionCapture, error) {
	if policy.DefaultHarness != "harness" || account != "key" {
		m.t.Error(policy, account)
	}
	chosen := client.ModelSelectionCapture(capture)
	return &chosen, m.say("choose")
}

type sending struct{ *world }

func (s sending) Send(_ context.Context, handle string) (bool, error) {
	if handle != "handle" {
		s.t.Error(handle)
	}
	return !s.full, s.say("send")
}

func (w *world) NowMillis() uint64 { return w.now }

func (w *world) parts() Dependencies {
	return Dependencies{Gate: &sync.Mutex{}, Tasks: held{w}, Intents: w, Models: models{w}, Sender: sending{w}, Clock: w,
		NewID: func() (string, error) { w.ids++; return "id-" + strconv.Itoa(w.ids), w.fail["id"] }}
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, fail: map[string]error{}, during: map[string]func(){}, file: peer.ReadFile{Text: "text", Bytes: 4}}
	service, err := New(w.parts())
	if err != nil {
		t.Fatal(err)
	}
	w.service = service
	return w
}

func (w *world) prepare() (*PrepareResult, error) {
	return w.service.Prepare(ctx, PrepareCommand{OperationID: "envelope", ID: id, Shown: "shown", SessionID: "session", TurnID: "turn",
		Workspace: "w", Label: "Work", Path: "note.md", Digest: "digest", Facts: task.Facts{Build: "then"}})
}

func (w *world) approve() error {
	_, err := w.service.Approve(ctx, ApproveCommand{OperationID: "approval", ID: id, PrincipalKey: "key", Seen: domainapproval.AccountObservation{PrincipalKey: "key"}})
	return err
}

func (w *world) submit(saved bool) (*SubmitResult, error) {
	return w.service.Submit(ctx, SubmitCommand{OperationID: "send", ID: id, Facts: task.Facts{Build: "now"}, Saved: saved, Confirmed: !w.unseen, Digest: [32]byte{7},
		Policy: client.ModelPolicy{DefaultHarness: "harness"}, Valid: func(peer.ReadCapture) bool { return !w.wrong }})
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
	for name, drop := range map[string]func(*Dependencies){
		"gate": func(d *Dependencies) { d.Gate = nil }, "tasks": func(d *Dependencies) { d.Tasks = nil }, "intents": func(d *Dependencies) { d.Intents = nil },
		"models": func(d *Dependencies) { d.Models = nil }, "sender": func(d *Dependencies) { d.Sender = nil }, "clock": func(d *Dependencies) { d.Clock = nil }, "ids": func(d *Dependencies) { d.NewID = nil },
	} {
		parts := (&world{t: t}).parts()
		drop(&parts)
		if service, err := New(parts); service != nil || !errors.Is(err, ErrDependencies) {
			t.Error(name, err)
		}
	}
}

// The reader that brings a second command also brings the page's answers to the
// first, so the second one never waits.
func TestACommandDuringAnotherIsRefusedAtOnce(t *testing.T) {
	w := approved(t)
	w.during["promote"] = func() {
		if _, err := w.prepare(); err != rules.ErrBusy {
			t.Error("prepare", err)
		}
		if err := w.approve(); err != rules.ErrBusy {
			t.Error("approve", err)
		}
		if _, err := w.service.Discard(ctx, DiscardCommand{ID: id}); err != rules.ErrBusy {
			t.Error("discard", err)
		}
		if _, err := w.submit(true); err != rules.ErrBusy {
			t.Error("submit", err)
		}
	}
	if out, err := w.submit(true); err != nil || !out.Sent {
		t.Fatal(out, err)
	}
	w.heard("judge", "resolve", "choose", "promote", "send")
}
