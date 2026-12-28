package authority

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
)

var errPort = errors.New("PORT_FAILURE")

// ready is the saved document of a running connector, as the recorded rows
// hold it.
func ready(t *testing.T) *document.Object {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/authority-change-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct{ Cases []struct{ Name, Text string } }
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	for _, c := range table.Cases {
		if c.Name != "document:ready" {
			continue
		}
		value, err := document.Decode([]byte(c.Text))
		if err != nil {
			t.Fatal(err)
		}
		object, _ := value.(*document.Object)
		parsed, err := document.Parse(object)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	t.Fatal("no document")
	return nil
}

// world is every port: what each answers, the failure a test gives it and the
// order they were asked in.
type world struct {
	// The receipt calls this case never makes.
	repo.VerificationReceipt
	saved *document.Object
	asked []string
	// failures name the calls that fail; on runs inside the named call.
	failures map[string]bool
	on       map[string]func()

	closed, agent, running, busy, starting, unresolved bool
	pending, continuity, unconfirmed                   bool
	claimed, open                                      bool
	// checking: a check that lasts between its calls has the slot.
	checking   bool
	generation string
	// editing: a workspace change is reserved. working is what an update waits for,
	// executing a command of the connector that runs on, and quiets counts what the
	// updates that were let in still hold off.
	editing, working, executing bool
	quiets                      int
	// commanded is what the owner of the connection was told.
	commanded []bool
	wishes
	missed  int
	stopped journal.StopRequest
}

func (w *world) reached(point string) error {
	w.asked = append(w.asked, point)
	if run := w.on[point]; run != nil {
		delete(w.on, point)
		run()
	}
	if w.failures[point] {
		return errPort
	}
	return nil
}

func (w *world) Current(context.Context) *document.Object { return w.saved }

func (w *world) Missed(context.Context) { w.missed++ }

// Stop is the settings owner's turn: it asks whether the stop is current before
// and after the intent, twice at the write and once after it.
func (w *world) Stop(ctx context.Context, stopped capability.StoppedPublication) (capability.Recorded, journal.StopSettingsReceipt) {
	lost := capability.Recorded{Status: capability.RecordUnknown, Code: codeWrite}
	refused := capability.Recorded{Status: capability.RecordRefused, Code: codeWrite}
	if !stopped.Current() || !stopped.Current() {
		return refused, journal.StopSettingsReceipt{}
	}
	next := w.saved.With("revision", w.saved.Count("revision")+1)
	plan := stopped.Selection.Plan(w.saved, next)
	if stopped.Admit(ctx, plan) != nil {
		return lost, journal.StopSettingsReceipt{}
	}
	if !stopped.Current() || !stopped.Current() || w.reached("write") != nil {
		return refused, journal.StopSettingsReceipt{}
	}
	w.saved = next
	if !stopped.Current() {
		return lost, journal.StopSettingsReceipt{}
	}
	return capability.Recorded{Status: capability.RecordDone, Document: next}, settings.Receipt(plan)
}

func (w *world) Status(context.Context) (journal.StopLedger, error) {
	ledger := journal.StopLedger{}
	if w.pending {
		ledger.Entries = []journal.StopEntry{{Phase: journal.StopEffectIntent}}
	}
	return ledger, w.reached("status")
}

func (w *world) Begin(_ context.Context, request journal.StopRequest) (journal.StopEntry, bool, error) {
	w.stopped = request
	request.RuntimeID, request.BackendGeneration, request.BuildID = "runtime", "backend", strings.Repeat("a", 64)
	return journal.StopEntry{Request: request, Phase: journal.StopEffectIntent}, true, w.reached("admit")
}

func (w *world) Advance(
	_ context.Context, _ string, phase journal.StopPhase, _ *journal.StopClosure, _ *journal.StopSettingsPlan,
	_ *journal.StopSettingsReceipt, _ *journal.StopCleanupReceipt,
) (journal.StopEntry, error) {
	return journal.StopEntry{Phase: phase}, w.reached(string(phase))
}

func (w *world) Pending(context.Context) (bool, error) { return w.continuity, w.reached("continuity") }

func (w *world) HasUnconfirmedStop(context.Context) (bool, error) {
	return w.unconfirmed, w.reached("unconfirmed")
}
func (w *world) ConfirmedStop(context.Context, capability.StartRevision) (capability.ConfirmedStop, bool) {
	return capability.ConfirmedStop{LifecycleID: "lifecycle", StopRevision: "1", PreparationRevision: "0"}, !w.failures["confirmed"]
}

func (w *world) Running() bool { return w.running }
func (w *world) Clear(context.Context) error {
	return w.reached("clear")
}
func (w *world) Busy() bool { return w.busy || w.claimed || w.checking }
func (w *world) EndChecks() { w.checking = false }

// Starting is the last fact a look reads: what runs on "looked" comes between
// that look and the reservation.
func (w *world) Starting() bool {
	was := w.starting
	if run := w.on["looked"]; run != nil {
		delete(w.on, "looked")
		run()
	}
	return was
}
func (w *world) Unresolved() bool { return w.unresolved }
func (w *world) Claim() (func(), bool) {
	if w.Busy() || w.failures["claim"] {
		return nil, false
	}
	w.claimed = true
	return func() {
		if run := w.on["freed"]; run != nil {
			delete(w.on, "freed")
			run()
		}
		w.claimed = false
	}, true
}
func (w *world) Binding() (connector.Binding, bool) {
	return connector.Binding{BuildID: strings.Repeat("a", 64), BackendGeneration: "backend", RuntimeID: "runtime",
		ConnectorGeneration: cmp.Or(w.generation, "1")}, !w.failures["binding"]
}

// Halt is the one owner of the connector's stops, whose order its own package
// keeps: the stop is recorded under its turn, then it runs as one step.
// StopIdle stands for the owner of the stops, which begins and confirms one.
func (w *world) StopIdle(context.Context) (bool, error) {
	if w.failures["idle"] {
		return false, nil
	}
	if err := w.reached("begin"); err != nil {
		return true, err
	}
	return true, w.reached("confirm")
}

func (w *world) Halt(ctx context.Context, halt capability.OriginalHalt) (capability.Halted, error) {
	// The ordinary halt records no original stop.
	if halt.Admit == nil {
		return capability.Halted{}, w.reached("halt")
	}
	if !halt.Admit(ctx) {
		return capability.Halted{}, errPort
	}
	return capability.Halted{Revision: capability.StartRevision{Lifetime: "lifecycle", Stop: 1},
		Closure: capability.Closure{Closed: !w.open, OperationID: "closure", Digest: "digest",
			BackendGeneration: "backend", RuntimeID: "runtime"}}, w.reached("halt")
}

// Closed is the question whether a drain is still current: each one is noted
// once a drain began. Before that it is the admission's own look.
func (w *world) Closed() bool {
	if slices.Contains(w.asked, "continuity") {
		w.asked = append(w.asked, "current")
	}
	if run := w.on["desktop asked"]; run != nil {
		run()
	}
	return w.closed
}
func (w *world) AgentActive() bool { return w.agent }
func (w *world) Facts() capability.ResumeFacts {
	return capability.ResumeFacts{Closed: w.closed, Agent: w.agent, Editing: w.editing}
}
func (w *world) QuietForUpdate() (func(), bool) {
	if w.working {
		return nil, false
	}
	w.quiets++
	return func() { w.quiets-- }, true
}

// wishes are the owners of the settings and of the folders, which note what they
// were asked.
type wishes struct {
	changes   []capability.AuthorityChange
	announced []string
	unchanged bool
	facts     []capability.AuthorityFacts
	added     []capability.AuthorityAddition
	verified  []capability.AuthorityVerification
	// marked are the calls that carried the owner's mark.
	marked []string
	// fails is what every change of these owners fails with.
	fails error
}

type markKey struct{}

func (w *wishes) ByOwner(ctx context.Context) context.Context {
	return context.WithValue(ctx, markKey{}, true)
}

func (w *wishes) note(ctx context.Context, call string) {
	if ctx.Value(markKey{}) != nil {
		w.marked = append(w.marked, call)
	}
}

func (w *wishes) Applied(change capability.AuthorityChange) (func(context.Context) (capability.Recorded, error), error) {
	w.changes = append(w.changes, change)
	if strings.Contains(string(change.Input), "none") {
		return nil, errPort
	}
	return func(ctx context.Context) (capability.Recorded, error) {
		w.note(ctx, "apply "+change.Kind)
		return capability.Recorded{Status: capability.RecordUnknown, Code: "LOST"}, w.fails
	}, nil
}

func (w *wishes) Announced(change capability.AuthorityChange) func(context.Context) func(bool) string {
	return func(ctx context.Context) func(bool) string {
		w.note(ctx, "announce "+change.Kind)
		w.announced = append(w.announced, change.Kind)
		return func(bool) string { w.announced = append(w.announced, "retracted"); return "" }
	}
}

func (w *wishes) Unchanged(context.Context, capability.AuthorityChange) bool { return w.unchanged }

func (w *wishes) Add(ctx context.Context, facts capability.AuthorityFacts, asked capability.AuthorityAddition) (capability.AuthorityAdded, error) {
	w.note(ctx, "add")
	w.facts, w.added = append(w.facts, facts), append(w.added, asked)
	return capability.AuthorityAdded{Recorded: capability.Recorded{Status: capability.RecordDone}, WorkspaceID: "folder"}, w.fails
}

func (w *wishes) Verify(ctx context.Context, facts capability.AuthorityFacts, asked capability.AuthorityVerification) (capability.AuthorityVerified, error) {
	w.note(ctx, "verify")
	w.facts, w.verified = append(w.facts, facts), append(w.verified, asked)
	return capability.AuthorityVerified{Recorded: capability.Recorded{Status: capability.RecordDone}, WritableByOthers: true, Drift: "same"}, w.fails
}

func (w *wishes) Identify(context.Context, string) (authority.RootIdentity, bool, error) {
	return authority.RootIdentity{}, false, w.fails
}

func (w *world) Remove(_ context.Context, parentID, effectID string) (journal.Removal, error) {
	return journal.Removal{ParentOperationID: parentID, EffectID: effectID}, w.reached("remove")
}

func open(t *testing.T) (*Service, *world) {
	t.Helper()
	w := &world{saved: ready(t), failures: map[string]bool{}, on: map[string]func(){}}
	ids := 0
	return New(Dependencies{
		Records: w, Stops: w, Continuity: w, Lifecycle: w, Connector: w, Receipts: w, Desktop: w,
		Changes: w, Folders: w, Slot: new(admission.Slot), AfterFunc: context.AfterFunc,
		Executing: func() bool { return w.executing },
		Commanded: func(_ context.Context, answered bool) { w.commanded = append(w.commanded, answered) },
		Now:       func() time.Time { return time.Unix(0, 0) },
		NewID:     func() string { ids++; return fmt.Sprintf("id-%d", ids) },
	}), w
}

// command is a parsed owner command.
func command(t *testing.T, text string) *document.Object {
	t.Helper()
	value, err := document.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	object, _ := value.(*document.Object)
	return object
}

func TestEveryAnswerShowsTheSettings(t *testing.T) {
	s, w := open(t)
	ctx := context.Background()
	for _, got := range []Outcome{s.refused(ctx, codeInput), s.unknown(ctx, codeWrite), s.answer(ctx, Done, "")} {
		if got.Document != w.saved {
			t.Error(got.Status, "shows no settings")
		}
	}
	s.deps.Records = nil
	result, err := s.Change(ctx, ChangeCommand{Command: command(t, `{"kind":"computer.rename"}`)})
	if err != nil || result.Status != Refused || result.Code != codeUnavailable || result.Document != nil {
		t.Fatal(result, err)
	}
}
