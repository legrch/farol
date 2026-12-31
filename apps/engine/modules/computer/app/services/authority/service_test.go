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

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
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

// worldSlot is the slot of a world, with the real checks.
type worldSlot struct {
	*world
	capability.CheckSlot
}

// world is every port: what each answers, the failure a test gives it and the
// order they were asked in.
type world struct {
	saved *document.Object
	asked []string
	// failures name the calls that fail; on runs inside the named call.
	failures map[string]bool
	on       map[string]func()

	closed, running, busy, starting, unresolved bool
	pending, continuity, unconfirmed            bool
	claimed, open, editing                      bool
	// checking: a check that lasts between its calls has the slot.
	checking   bool
	generation string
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

func (w *world) Current(context.Context) *document.Object {
	if run := w.on["read"]; run != nil {
		run()
	}
	return w.saved
}

func (w *world) Missed(context.Context) { w.missed++ }

// Stop is the settings owner's turn: it asks whether the stop is current before
// and after the intent, twice at the write and once after it.
func (w *world) Stop(ctx context.Context, stopped capability.StoppedPublication) (connector.Recorded, journal.StopSettingsReceipt) {
	lost := connector.Recorded{Status: connector.RecordUnknown, Code: codeWrite}
	refused := connector.Recorded{Status: connector.RecordRefused, Code: codeWrite}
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
	return connector.Recorded{Status: connector.RecordDone, Document: next}, settings.Receipt(plan)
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

func (w *world) TransitionStatus(context.Context) (journal.Custody, error) {
	return journal.Custody{Restricted: w.continuity, Delivery: "not_recorded"}, w.reached("continuity")
}

func (w *world) HasUnconfirmedStop(context.Context) (bool, error) {
	return w.unconfirmed, w.reached("unconfirmed")
}

func (w *world) ConfirmedStop(context.Context, connector.StartRevision) (capability.ConfirmedStop, bool) {
	return capability.ConfirmedStop{LifecycleID: "lifecycle", StopRevision: "1", PreparationRevision: "0"}, !w.failures["confirmed"]
}

func (w *world) Busy() bool { return w.busy || w.claimed || w.checking }

func (w *world) EndChecks() { w.checking = false }

// State is the last fact a look reads: what runs on "looked" comes between that
// look and the reservation.
func (w *world) State() connector.Process {
	state := connector.Process{Running: w.running, Starting: w.starting, Unresolved: w.unresolved}
	if run := w.on["looked"]; run != nil {
		delete(w.on, "looked")
		run()
	}
	return state
}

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

func (w *world) Binding() (wire.Binding, bool) {
	return wire.Binding{BuildID: strings.Repeat("a", 64), BackendGeneration: "backend", RuntimeID: "runtime",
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
	return capability.Halted{Revision: connector.StartRevision{Lifetime: "lifecycle", Stop: 1},
		Closure: capability.Closure{Closed: !w.open, OperationID: "closure", Digest: "digest",
			BackendGeneration: "backend", RuntimeID: "runtime"}}, w.reached("halt")
}

// Closed is the question whether a drain is still current: each one is noted
// once a drain began. Before that it is the admission's own look.
func (w *world) Facts() host.Facts {
	if slices.Contains(w.asked, "continuity") {
		w.asked = append(w.asked, "current")
	}
	if run := w.on["desktop asked"]; run != nil {
		run()
	}
	return host.Facts{Closed: w.closed, Editing: w.editing}
}

// wishes are the owners of the settings and of the folders, which note what they
// were asked.
type wishes struct {
	capability.AuthorityChanges
	changes   []authority.Change
	announced []string
	facts     []rules.Facts
	added     []authority.Addition
	verified  []authority.Verification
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

func (w *wishes) Applied(change authority.Change) (func(context.Context) (connector.Recorded, error), error) {
	w.changes = append(w.changes, change)
	if strings.Contains(string(change.Input), "none") {
		return nil, errPort
	}
	return func(ctx context.Context) (connector.Recorded, error) {
		w.note(ctx, "apply "+change.Kind)
		return connector.Recorded{Status: connector.RecordUnknown, Code: "LOST"}, w.fails
	}, nil
}

func (w *wishes) Announced(change authority.Change) func(context.Context) func(bool) string {
	return func(ctx context.Context) func(bool) string {
		w.note(ctx, "announce "+change.Kind)
		w.announced = append(w.announced, change.Kind)
		return func(bool) string { w.announced = append(w.announced, "retracted"); return "" }
	}
}

func (w *wishes) Add(ctx context.Context, facts rules.Facts, asked authority.Addition) (capability.AuthorityAdded, error) {
	w.note(ctx, "add")
	w.facts, w.added = append(w.facts, facts), append(w.added, asked)
	return capability.AuthorityAdded{Recorded: connector.Recorded{Status: connector.RecordDone}, WorkspaceID: "folder", Revision: 7}, w.fails
}

func (w *wishes) Verify(ctx context.Context, facts rules.Facts, asked authority.Verification) (connector.AuthorityVerified, error) {
	w.note(ctx, "verify")
	w.facts, w.verified = append(w.facts, facts), append(w.verified, asked)
	return connector.AuthorityVerified{Recorded: connector.Recorded{Status: connector.RecordDone}, WritableByOthers: true, Drift: "same"}, w.fails
}

func (w *wishes) Identify(context.Context, string) (authority.RootIdentity, bool, error) {
	return authority.RootIdentity{}, false, w.fails
}

func open(t *testing.T) (*Service, *world) {
	t.Helper()
	w := &world{saved: ready(t), failures: map[string]bool{}, on: map[string]func(){}}
	ids := 0
	slot := worldSlot{w, new(admission.Slot)}
	return New(Dependencies{
		Reservation: reservation.New(reservation.Dependencies{Desktop: w, Slot: slot, Stops: w, Starts: w, Records: w}),
		Records:     w, Stops: w, Continuity: w, Lifecycle: w, Starts: w, Session: w, Ended: func(bool) {}, Desktop: w,
		Changes: w, Folders: w, Codex: &program{w: w}, Slot: slot, AfterFunc: context.AfterFunc,
		Commanded: func(_ context.Context, answered bool) { w.commanded = append(w.commanded, answered) },
		Now:       func() time.Time { return time.Unix(0, 0) },
		NewID:     func() string { ids++; return fmt.Sprintf("id-%d", ids) },
	}), w
}

// reservationOf is the reservation that s takes.
func reservationOf(s *Service) *reservation.Capability {
	owner, _ := s.deps.Reservation.(*reservation.Capability)
	return owner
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

// owned answers the halt and the idle Stop of a connector as it is told to.
type owned struct {
	capability.AuthorityStarts
	halted    capability.Halted
	asked     capability.OriginalHalt
	idle, did bool
	err       error
	// unbound: no session is open.
	unbound bool
	// idling runs inside StopIdle.
	idling func()
}

func (o *owned) State() connector.Process { return connector.Process{} }

func (o *owned) Halt(_ context.Context, halt capability.OriginalHalt) (capability.Halted, error) {
	o.asked = halt
	return o.halted, o.err
}

func (o *owned) StopIdle(context.Context) (bool, error) {
	if o.idling != nil {
		o.idling()
	}
	return o.did, o.err
}

func (o *owned) Binding() (wire.Binding, bool) {
	return wire.Binding{RuntimeID: "runtime"}, !o.unbound
}

func TestAHaltIsConfirmedOrAnError(t *testing.T) {
	want := capability.Halted{Revision: connector.StartRevision{Lifetime: "host", Stop: 2},
		Closure: capability.Closure{Closed: true, OperationID: "close", Digest: "digest",
			BackendGeneration: "backend", RuntimeID: "runtime"}}
	lost := errors.New("unconfirmed")
	o := &owned{halted: want, err: lost}
	ended := 0
	s := &Service{deps: Dependencies{Starts: o, Ended: func(live bool) {
		if live {
			ended++
		}
	}}}
	halt := capability.OriginalHalt{Parent: "parent", Admit: func(context.Context) bool { return true }}
	if got, err := s.halt(context.Background(), halt); !errors.Is(err, lost) || got != (capability.Halted{}) || ended != 0 {
		t.Fatal(got, err, ended)
	}
	o.err = nil
	got, err := s.halt(context.Background(), halt)
	if err != nil || got != want || o.asked.Parent != "parent" || o.asked.Admit == nil || ended != 1 {
		t.Fatal(got, err, o.asked.Parent, ended)
	}
	// One that closed no session ended no live connector.
	o.halted.Closure = capability.Closure{}
	if _, err := s.halt(context.Background(), halt); err != nil || ended != 1 {
		t.Fatal(err, ended)
	}
}
