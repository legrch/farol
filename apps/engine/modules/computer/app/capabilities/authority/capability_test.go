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
	"sync"
	"testing"
	"time"

	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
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
	var table struct {
		Cases []struct {
			Name string
			Text string
		}
	}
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
	capabilityport.CheckSlot
}

// world is every port: what each answers, the failure a test gives it and the
// order they were asked in.
type world struct {
	saved *document.Object
	asked []string
	// failures name the calls that fail; on runs inside the named call.
	failures map[string]bool
	on       map[string]func()

	closed      bool
	running     bool
	busy        bool
	starting    bool
	unresolved  bool
	pending     bool
	continuity  bool
	unconfirmed bool
	claimed     bool
	open        bool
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

func (w *world) Miss(context.Context) { w.missed++ }

// Stop is the settings owner's turn: it asks whether the stop is current before
// and after the intent, twice at the write and once after it.
func (w *world) RecordStop(ctx context.Context, stopped capabilityport.AuthorityRecordsStopParams) *capabilityport.AuthorityRecordsStopResult {
	lost := connector.Recorded{
		Status: connector.RecordUnknown,
		Code:   codeWrite,
	}
	refused := connector.Recorded{
		Status: connector.RecordRefused,
		Code:   codeWrite,
	}
	if !stopped.Current() || !stopped.Current() {
		return &capabilityport.AuthorityRecordsStopResult{
			Recorded: refused,
		}
	}
	next := w.saved.With("revision", w.saved.Count("revision")+1)
	plan := stopped.Selection.Plan(w.saved, next)
	if stopped.Admit(ctx, plan) != nil {
		return &capabilityport.AuthorityRecordsStopResult{
			Recorded: lost,
		}
	}
	if !stopped.Current() || !stopped.Current() || w.reached("write") != nil {
		return &capabilityport.AuthorityRecordsStopResult{
			Recorded: refused,
		}
	}
	w.saved = next
	if !stopped.Current() {
		return &capabilityport.AuthorityRecordsStopResult{
			Recorded: lost,
		}
	}
	return &capabilityport.AuthorityRecordsStopResult{
		Recorded: connector.Recorded{
			Status:   connector.RecordDone,
			Document: next,
		},
		Receipt: settings.Receipt(plan),
	}
}

func (w *world) Status(context.Context) (journal.StopLedger, error) {
	ledger := journal.StopLedger{}
	if w.pending {
		ledger.Entries = []journal.StopEntry{{Phase: journal.StopEffectIntent}}
	}
	return ledger, w.reached("status")
}

func (w *world) Begin(_ context.Context, stopRequest journal.StopRequest) (*capabilityport.OriginalStopBeginResult, error) {
	w.stopped = stopRequest
	stopRequest.RuntimeID, stopRequest.BackendGeneration, stopRequest.BuildID = "runtime", "backend", strings.Repeat("a", 64)
	err := w.reached("admit")
	if err != nil {
		return nil, err
	}
	return &capabilityport.OriginalStopBeginResult{
		Entry: journal.StopEntry{
			Request: stopRequest,
			Phase:   journal.StopEffectIntent,
		},
		First: true,
	}, nil
}

func (w *world) Advance(
	_ context.Context, params capabilityport.AdvanceParams) (journal.StopEntry, error) {
	phase := params.Phase

	return journal.StopEntry{Phase: phase}, w.reached(string(phase))
}

func (w *world) TransitionStatus(context.Context) (journal.Custody, error) {
	return journal.Custody{
		Restricted: w.continuity,
		Delivery:   "not_recorded",
	}, w.reached("continuity")
}

func (w *world) HasUnconfirmedStop(context.Context) (bool, error) {
	return w.unconfirmed, w.reached("unconfirmed")
}

func (w *world) ConfirmedStop(context.Context, connector.StartRevision) *capabilityport.ConfirmedStop {
	if !(!w.failures["confirmed"]) {
		return nil
	}
	return &capabilityport.ConfirmedStop{
		LifecycleID:         "lifecycle",
		StopRevision:        "1",
		PreparationRevision: "0",
	}
}

func (w *world) Busy() bool { return w.busy || w.claimed || w.checking }

func (w *world) EndChecks() { w.checking = false }

// State is the last fact a look reads: what runs on "looked" comes between that
// look and the reservation.
func (w *world) State() connector.Process {
	state := connector.Process{
		Running:    w.running,
		Starting:   w.starting,
		Unresolved: w.unresolved,
	}
	if run := w.on["looked"]; run != nil {
		delete(w.on, "looked")
		run()
	}
	return state
}

func (w *world) Claim() func() {
	if w.Busy() || w.failures["claim"] {
		return nil
	}
	w.claimed = true
	return func() {
		if run := w.on["freed"]; run != nil {
			delete(w.on, "freed")
			run()
		}
		w.claimed = false
	}
}

func (w *world) Binding() *identity.Binding {
	if !(!w.failures["binding"]) {
		return nil
	}
	return &identity.Binding{
		BuildID:             strings.Repeat("a", 64),
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		ConnectorGeneration: cmp.Or(w.generation, "1"),
	}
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

func (w *world) Halt(ctx context.Context, halt capabilityport.OriginalHalt) (capabilityport.Halted, error) {
	// The ordinary halt records no original stop.
	if halt.Admit == nil {
		return capabilityport.Halted{}, w.reached("halt")
	}
	if !halt.Admit(ctx) {
		return capabilityport.Halted{}, errPort
	}
	return capabilityport.Halted{Revision: connector.StartRevision{
		Lifetime: "lifecycle",
		Stop:     1,
	},
		Closure: capabilityport.Closure{
			Closed:            !w.open,
			OperationID:       "closure",
			Digest:            "digest",
			BackendGeneration: "backend",
			RuntimeID:         "runtime",
		}}, w.reached("halt")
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
	return host.Facts{Closed: w.closed}
}

// wishes are the owners of the settings and of the folders, which note what they
// were asked.
type wishes struct {
	changes   []request.Change
	announced []string
	facts     []folder.Facts
	added     []authority.Addition
	verified  []authority.Verification
	// marked are the calls that carried the owner's mark.
	marked []string
	// fails is what every change of these owners fails with.
	fails error
}

func (w *wishes) note(ctx context.Context, call string) {
	if ctx.Value(capabilityport.ByOwner{}) != nil {
		w.marked = append(w.marked, call)
	}
}

// Record makes the change of a command, which these owners lose. One that fails
// says nothing.
func (w *wishes) Record(ctx context.Context, change request.Change) connector.Recorded {
	w.note(ctx, "apply "+change.Kind)
	w.changes = append(w.changes, change)
	if w.fails != nil {
		return connector.Recorded{}
	}
	return connector.Recorded{
		Status: connector.RecordUnknown,
		Code:   "LOST",
	}
}

func (w *wishes) Announce(ctx context.Context, change request.Change) func(bool) string {
	w.note(ctx, "announce "+change.Kind)
	w.announced = append(w.announced, change.Kind)
	return func(bool) string { w.announced = append(w.announced, "retracted"); return "" }
}

func (w *wishes) Add(ctx context.Context, params capabilityport.AddParams) (capabilityport.AuthorityAdded, error) {
	facts := params.Facts
	asked := params.Addition

	w.note(ctx, "add")
	w.facts, w.added = append(w.facts, facts), append(w.added, asked)
	return capabilityport.AuthorityAdded{
		Recorded:    connector.Recorded{Status: connector.RecordDone},
		WorkspaceID: "folder",
		Revision:    7,
	}, w.fails
}

func (w *wishes) Verify(ctx context.Context, params capabilityport.FolderVerifyParams) (connector.AuthorityVerified, error) {
	facts := params.Facts
	asked := params.Verification

	w.note(ctx, "verify")
	w.facts, w.verified = append(w.facts, facts), append(w.verified, asked)
	return connector.AuthorityVerified{
		Recorded:         connector.Recorded{Status: connector.RecordDone},
		WritableByOthers: true,
		Drift:            "same",
	}, w.fails
}

func (w *wishes) Identify(context.Context, string) (*capabilityport.IdentifyResult, error) {
	if w.fails != nil {
		return nil, w.fails
	}
	return &capabilityport.IdentifyResult{}, nil
}

func open(t *testing.T) (*Capability, *world) {
	t.Helper()
	w := &world{
		saved:    ready(t),
		failures: map[string]bool{},
		on:       map[string]func(){},
	}
	ids := 0
	targetSlot := worldSlot{w, slotcap.New(&sync.Mutex{})}
	return New(Deps{
		Reservation: reservationcap.New(reservationcap.Deps{
			Desktop: w,
			Slot:    targetSlot,
			Stops:   w,
			Starts:  w,
			Records: w,
		}),
		Records:    w,
		Stops:      w,
		Continuity: w,
		Lifecycle:  w,
		Starts:     w,
		Session:    w,
		Resume:     endings(func(bool) {}),
		Desktop:    w,
		Folders:    w,
		Codex:      &program{w: w},
		Slot:       targetSlot,
		Connection: commands(func(_ context.Context, answered bool) { w.commanded = append(w.commanded, answered) }),
		Now:        func() time.Time { return time.Unix(0, 0) },
		IDs:        freshIDs(func() string { ids++; return fmt.Sprintf("id-%d", ids) }),
	}), w
}

// reservationOf is the reservation that s takes.
func reservationOf(s *Capability) *reservationcap.Capability {
	owner, _ := s.deps.Reservation.(*reservationcap.Capability)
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
	capabilityport.AuthorityStarts
	halted capabilityport.Halted
	asked  capabilityport.OriginalHalt
	idle   bool
	did    bool
	err    error
	// unbound: no session is open.
	unbound bool
	// idling runs inside StopIdle.
	idling func()
}

func (o *owned) State() connector.Process { return connector.Process{} }

func (o *owned) Halt(_ context.Context, halt capabilityport.OriginalHalt) (capabilityport.Halted, error) {
	o.asked = halt
	return o.halted, o.err
}

func (o *owned) StopIdle(context.Context) (bool, error) {
	if o.idling != nil {
		o.idling()
	}
	return o.did, o.err
}

func (o *owned) Binding() *identity.Binding {
	if !(!o.unbound) {
		return nil
	}
	return &identity.Binding{RuntimeID: "runtime"}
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
	result, err := (writer{authority: s}).Change(ctx, ChangeCommand{Command: command(t, `{"kind":"computer.rename"}`)})
	if err != nil || result.Status != Refused || result.Code != codeUnavailable || result.Document != nil {
		t.Fatal(result, err)
	}
}

type freshIDs func() string

func (f freshIDs) NewID() string {
	return f()
}

type observations func(string)

func (f observations) Observed(line string) {
	f(line)
}

type endings func(bool)

func (f endings) Ended(live bool) {
	f(live)
}

type commands func(context.Context, bool)

func (f commands) Commanded(ctx context.Context, p capabilityport.CommandedParams) {
	f(ctx, p.Answered)
}

func (commands) Moved() {}
