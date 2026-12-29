package start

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

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

var build = strings.Repeat("a", 64)

// recorded is one starting document of the desktop's rows.
func recorded(t *testing.T, name string) *document.Object {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/connector-start-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct{ Cases []struct{ Name, Text string } }
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	for _, c := range table.Cases {
		if c.Name == "document "+name {
			value, err := document.Decode([]byte(c.Text))
			if err != nil {
				t.Fatal(err)
			}
			held, _ := value.(*document.Object)
			return held
		}
	}
	t.Fatal("no document", name)
	return nil
}

// world is every owner around a start, in memory. answers says how a call of
// that name behaves and hooks what happens during it.
type world struct {
	// The receipt calls this case never makes.
	repo.VerificationReceipt
	mu       sync.Mutex
	document *document.Object
	withheld bool
	events   []string
	answers  map[string]string
	hooks    map[string]func()

	closed, configuring, fresh, running, unresolved bool
	// resourcesEnded is the context of the resources read as it ended, as are
	// probeEnded of the client's probe and doctorEnded of its doctor.
	resourcesEnded, probeEnded, doctorEnded error
	pending                                 bool
	reserved, claimed                       bool
	// ownerless: nobody can say who holds the reservation.
	ownerless bool
	// directory is where the app now has its resources, /code where empty.
	directory string
	// configured is the MCP command the client was last configured with.
	configured client.TunnelMCP
	// shared: a check holds the slot, which is then taken but not held alone.
	shared  bool
	binding *wire.Binding
	// held: a client, or what it started, holds the client's lock.
	held       bool
	ended      connector.Session
	stops      int
	prepared   connector.StartRevision
	ids        int
	verdicts   []connector.Verdict
	generation string
	opened     []capability.OpenRequest
	orders     []capability.CloseOrder
	// rows are those of the operations log, kept apart from the calls.
	rows []string
}

func newWorld(t *testing.T, name string) (*world, *Service) {
	t.Helper()
	w := &world{document: recorded(t, name), answers: map[string]string{}, hooks: map[string]func(){}}
	w.binding = &wire.Binding{BuildID: build, ProfileID: "profile", BackendGeneration: "backend",
		RuntimeID: "runtime", ConnectorGeneration: "1"}
	return w, w.service()
}

// service is one process's owner over the world.
func (w *world) service() *Service {
	return New(Dependencies{
		Records: w, Reservation: w, Slot: w, Stops: w, Lifecycle: w, Session: sessions{w}, Tunnel: tunnels{w},
		Samples: w, Keys: w, Receipts: w, Desktop: w, Log: w,
		MCP:     client.TunnelMCP{Program: "/farol", Command: "computer-mcp"},
		Root:    func() (string, bool) { return "root", true },
		Held:    func(string) bool { w.mu.Lock(); defer w.mu.Unlock(); return w.held },
		BuildID: build,
		Now:     func() time.Time { return time.Unix(0, 0) },
		NewID: func() string {
			w.ids++
			return "id-" + string(rune('a'+w.ids))
		},
		Wait: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
}

func (w *world) logged(row string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rows = append(w.rows, row)
}

func (w *world) Begin(_ context.Context, operation capability.ConnectorOperation) func(context.Context, capability.ConnectorEnd) {
	w.asked("row")
	w.logged(operation.Source + " " + operation.Kind + " pending")
	return func(_ context.Context, end capability.ConnectorEnd) {
		w.logged(fmt.Sprintf("%s %q %v", operation.Kind, end.Code, end.Lost))
	}
}

func (w *world) Sampled(_ context.Context, sample capability.ConnectorSample) {
	w.logged(sample.Runtime + " " + sample.State)
}

// wrote compares the rows written since the last call.
func (w *world) wrote(t *testing.T, rows ...string) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.Equal(w.rows, rows) {
		t.Fatalf("rows\n got %q\nwant %q", w.rows, rows)
	}
	w.rows = nil
}

func (w *world) call(event string) string {
	w.mu.Lock()
	w.events = append(w.events, event)
	hook, answer := w.hooks[event], w.answers[event]
	w.mu.Unlock()
	if hook != nil {
		hook()
	}
	return answer
}

// held is the tunnel owner's word for a client it does not own.
func held() error {
	return failure.New(failure.Unknown, client.TunnelEarlierClient)
}

func (w *world) port(event string) error {
	switch w.call(event) {
	case "":
		return nil
	case "held":
		return held()
	}
	return errors.New("synthetic")
}

func (w *world) calls() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.events)
}

func (w *world) called(event string) bool { return slices.Contains(w.calls(), event) }

func (w *world) Current(context.Context) *document.Object {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.document
}

func (w *world) Withheld(context.Context) bool { return w.withheld }

func (w *world) change(event string, rule func(connector.Settings) (connector.Delta, error)) connector.Recorded {
	if w.call(event) != "" {
		return connector.Recorded{Status: connector.RecordUnknown, Code: codeWrite, Document: w.Current(nil)}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	next, err := settings.Recorded(rule)(w.document)
	if err != nil {
		return connector.Recorded{Status: connector.RecordRefused, Code: err.Error(), Document: w.document}
	}
	w.document = next
	return connector.Recorded{Status: connector.RecordDone, Document: next}
}

const stamp = "2026-10-04T09:00:00.000Z"

func (w *world) Stopped(_ context.Context, stop connector.Stop, _ time.Time) connector.Recorded {
	return w.change("stopped", func(s connector.Settings) (connector.Delta, error) {
		return connector.PublishStop(s, stop, stamp)
	})
}
func (w *world) Runtime(_ context.Context, seen connector.RuntimeObservation, _ time.Time) connector.Recorded {
	w.generation = seen.RuntimeGeneration
	return w.change("runtime:"+string(seen.State), func(s connector.Settings) (connector.Delta, error) {
		return connector.ObserveRuntime(s, seen, stamp)
	})
}
func (w *world) Challenge(_ context.Context, request connector.ChallengeRequest, _ time.Time) connector.Recorded {
	return w.change("challenge", func(s connector.Settings) (connector.Delta, error) {
		return connector.PrepareChallenge(s, request, stamp)
	})
}
func (w *world) CredentialMissing(context.Context) connector.Recorded {
	return w.change("credential", func(s connector.Settings) (connector.Delta, error) {
		return connector.RecordCredential(s, connector.CredentialMissing)
	})
}
func (w *world) App(_ context.Context, selection connector.AppSelection) connector.Recorded {
	return w.change("app", func(s connector.Settings) (connector.Delta, error) { return connector.SelectApp(s, selection) })
}
func (w *world) Client(_ context.Context, selection connector.ClientSelection, _ time.Time) connector.Recorded {
	return w.change("client", func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectClient(s, selection, stamp)
	})
}

// asked runs what happens while a question that is no event is asked.
func (w *world) asked(question string) {
	w.mu.Lock()
	hook := w.hooks[question]
	w.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func (w *world) HoldStart(context.Context) (func(), bool) {
	w.asked("hold")
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.reserved {
		return nil, false
	}
	w.reserved = true
	return func() { w.mu.Lock(); w.reserved = false; w.mu.Unlock() }, true
}
func (w *world) Held(context.Context) bool {
	w.asked("held")
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.reserved || w.ownerless
}
func (w *world) Stands(context.Context) bool {
	w.asked("held")
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.reserved
}
func (w *world) Claim() (func(), bool) {
	w.asked("claim")
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.claimed || w.shared {
		return nil, false
	}
	w.claimed = true
	return func() { w.mu.Lock(); w.claimed = false; w.mu.Unlock() }, true
}
func (w *world) Busy() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.claimed || w.shared }

// EndChecks frees what a check holds, as the slot does.
func (w *world) EndChecks()    { w.mu.Lock(); defer w.mu.Unlock(); w.shared = false }
func (w *world) Claimed() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.claimed }

func (w *world) Status(context.Context) (journal.StopLedger, error) {
	switch w.call("original-stop") {
	case "":
		return journal.StopLedger{}, nil
	case "restricted":
		return journal.StopLedger{Entries: []journal.StopEntry{{}}}, nil
	case "poisoned":
		return journal.StopLedger{Entries: []journal.StopEntry{{}}}, errors.New("unreadable")
	case "released":
		return journal.StopLedger{Released: "left", Entries: []journal.StopEntry{{Request: journal.StopRequest{OperationID: "left"}}}}, nil
	}
	return journal.StopLedger{}, errors.New("unreadable")
}
func (w *world) ForgetReleasedStop(context.Context) error { return w.port("forget-stop") }

func (w *world) revision() connector.StartRevision {
	return connector.StartRevision{Lifetime: "host", Stop: w.stops}
}

// foreign is a Stop somebody else asks for.
func (w *world) foreign() { w.stops, w.pending = w.stops+1, true }

func (w *world) Revision(context.Context) (connector.StartRevision, error) {
	w.asked("revision")
	return w.revision(), nil
}
func (w *world) Prepare(_ context.Context, _ string, seen connector.StartRevision) error {
	w.prepared = seen
	if err := w.port("prepare"); err != nil {
		return err
	}
	if seen != w.revision() {
		return errors.New("COMPUTER_MCP_PREPARATION_STOPPED")
	}
	w.pending = false
	return nil
}
func (w *world) HasUnconfirmedStop(context.Context) (bool, error) {
	w.asked("unconfirmed")
	w.mu.Lock()
	defer w.mu.Unlock()
	switch w.answers["unconfirmed"] {
	case "":
		return w.pending, nil
	case "pending":
		return true, nil
	}
	return false, errors.New("unreadable")
}

// A Stop that could not be marked outranks older ones and leaves none standing.
func (w *world) BeginStop(context.Context) (connector.StartRevision, error) {
	w.stops++
	err := w.port("begin-stop")
	w.pending = w.pending || err == nil
	return w.revision(), err
}
func (w *world) WaitForStop(context.Context) error { return w.port("wait-stop") }
func (w *world) ConfirmStop(_ context.Context, seen connector.StartRevision) error {
	err := w.port("confirm-stop")
	if err == nil && seen != w.revision() {
		err = errors.New("COMPUTER_MCP_STOP_UNCONFIRMED")
	}
	w.pending = w.pending && err != nil
	return err
}

type sessions struct{ w *world }

func (s sessions) Open(ctx context.Context, request capability.OpenRequest) (capability.Opened, error) {
	s.w.opened = append(s.w.opened, request)
	switch s.w.call("open") {
	case "":
	case "bare":
		return capability.Opened{}, nil
	default:
		return capability.Opened{}, errors.New("an answer nobody classified")
	}
	if ctx.Err() != nil {
		return capability.Opened{}, ctx.Err()
	}
	s.w.binding = &wire.Binding{BuildID: build, ProfileID: "profile", BackendGeneration: "successor",
		RuntimeID: request.RuntimeID, ConnectorGeneration: "1"}
	return capability.Opened{LaunchFile: "/launch", LaunchSHA256: build}, nil
}

func (s sessions) Binding() (wire.Binding, bool) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	if s.w.binding == nil {
		return wire.Binding{}, false
	}
	return *s.w.binding, true
}
func (s sessions) LimitReached(ctx context.Context) (time.Time, bool) {
	// A hook makes it a question that waits behind the session's work: it has no
	// answer until its context ends.
	if hook := s.w.hooks["limit"]; hook != nil {
		hook()
		select {
		case <-ctx.Done():
		case <-time.After(time.Minute):
			panic("the limit question outlived its withdrawal")
		}
		return time.Time{}, false
	}
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	if s.w.answers["limit"] == "" {
		return time.Time{}, false
	}
	return reopens, true
}

// reopens is when the fake session admits an open again.
var reopens = time.Unix(1900000600, 0)

func (s sessions) Last() connector.Session {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	if s.w.binding != nil {
		return connector.Session{Binding: *s.w.binding, Open: true}
	}
	return s.w.ended
}

func (s sessions) Close(_ context.Context, order capability.CloseOrder) (connector.Closure, error) {
	s.w.mu.Lock()
	s.w.orders = append(s.w.orders, order)
	s.w.mu.Unlock()
	answer := s.w.call("close-session")
	if answer == "fail" {
		return connector.Closure{}, errors.New("synthetic")
	}
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	closure := connector.Closure{}
	if answer != "nothing" && s.w.binding != nil {
		closure = connector.Closure{Closed: true, Binding: *s.w.binding, Recovery: "settled"}
		if answer == "crossed" {
			closure.Binding.BackendGeneration = "other"
		} else if answer != "" {
			closure.Recovery = answer
		}
	}
	if s.w.binding != nil {
		s.w.ended = connector.Session{Binding: *s.w.binding, Ended: order.Ended}
	}
	s.w.binding = nil
	return closure, nil
}

type tunnels struct{ w *world }

func (c tunnels) Probe(ctx context.Context, selection tunnel.Selection) (*tunnel.Probed, error) {
	err := c.w.port("probe")
	c.w.probeEnded = ctx.Err()
	// An ended command fails, as the real one does.
	if err = errors.Join(err, ctx.Err()); err != nil {
		return nil, err
	}
	return &tunnel.Probed{Executable: *selection.Expected, Version: "1.2.3"}, nil
}
func (c tunnels) Verify(context.Context, tunnel.Executable) error { return c.w.port("verify") }
func (c tunnels) Configure(ctx context.Context, configuration client.TunnelConfiguration) error {
	c.w.configured = configuration.MCP
	switch answer := c.w.call("configure"); answer {
	case "":
	case "refused":
		return failure.New(failure.Refused, string(connector.RefusedConfigure))
	default:
		return errors.New(answer)
	}
	// The owner prepares before it asks its last question, and writes after it.
	c.w.asked("writing")
	if err := errors.Join(configuration.Check(ctx), configuration.Confirm(ctx)); err != nil {
		return err
	}
	c.w.call("profile-write")
	return nil
}
func (c tunnels) Doctor(ctx context.Context, doctor client.TunnelDoctor) error {
	c.w.asked("diagnosing")
	if err := doctor.Check(ctx); err != nil {
		return err
	}
	answer := c.w.call("doctor")
	c.w.doctorEnded = ctx.Err()
	switch answer {
	case "":
		// An ended command fails, as the real one does.
		return ctx.Err()
	case "lost":
		return failure.New(failure.Unknown, "CONNECTOR_DOCTOR_OUTCOME_UNKNOWN")
	}
	return errors.New("synthetic")
}
func (c tunnels) Start(ctx context.Context, start client.TunnelStart) (*client.TunnelStarted, error) {
	// The owner prepares before it asks its last question.
	if hook := c.w.hooks["preparing"]; hook != nil {
		hook()
	}
	// An earlier client holds the lock: the owner waits, a bounded time.
	if hook := c.w.hooks["lock-held"]; hook != nil {
		hook()
		for bound := time.After(2 * time.Second); start.Wait == nil || start.Wait(ctx) == nil; {
			select {
			case <-bound:
				c.w.call("waited-out")
				return nil, held()
			case <-time.After(time.Millisecond):
			}
		}
		return nil, failure.New(failure.Refused, "CONNECTOR_ADMISSION_WITHDRAWN")
	}
	// The owner reads again what the client runs from, after its wait.
	if start.Recheck != nil && start.Recheck(ctx) != nil {
		if start.Wait != nil && start.Wait(ctx) != nil {
			return nil, failure.New(failure.Refused, "CONNECTOR_ADMISSION_WITHDRAWN")
		}
		return &client.TunnelStarted{Outcome: client.TunnelUnreachable, RuntimeGeneration: strings.Repeat("f", 64)}, nil
	}
	if err := start.Confirm(ctx); err != nil {
		return nil, err
	}
	answer := c.w.call("start")
	c.w.running = true
	switch answer {
	case "lost":
		return nil, errors.New("no answer")
	case "held":
		c.w.running = false
		return nil, held()
	case "unknown":
		return &client.TunnelStarted{Outcome: client.TunnelUnknown, RuntimeGeneration: strings.Repeat("f", 64)}, nil
	}
	if start.Check(ctx) != nil {
		// The client runs: the wait ended and what came of it is not known.
		return nil, failure.New(failure.Unknown, "CONNECTOR_ADMISSION_WITHDRAWN")
	}
	return &client.TunnelStarted{Outcome: client.TunnelReady, RuntimeGeneration: strings.Repeat("f", 64)}, nil
}
func (c tunnels) Stop() error {
	err := c.w.port("tunnel-stop")
	if err == nil {
		c.w.running = false
	}
	return err
}
func (c tunnels) Closing(announce bool) {
	if announce {
		c.w.call("closing")
	} else {
		c.w.call("closing-back")
	}
}
func (c tunnels) State() tunnel.State {
	c.w.mu.Lock()
	seen, hook := tunnel.State{Running: c.w.running, Unresolved: c.w.unresolved}, c.w.hooks["tunnel-state"]
	c.w.mu.Unlock()
	if hook != nil {
		hook()
	}
	return seen
}

func (w *world) Sample(context.Context, string) (connector.Verdict, bool) {
	w.call("sample")
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.verdicts) == 0 {
		return "", false
	}
	verdict := w.verdicts[0]
	w.verdicts = w.verdicts[1:]
	return verdict, true
}

func (w *world) Reference(context.Context) (string, bool, error) {
	switch w.call("key") {
	case "":
		return "file:/key", true, nil
	case "missing":
		return "", false, nil
	}
	return "", false, errors.New("synthetic")
}
func (w *world) Clear(context.Context) error { return w.port("receipt-clear") }
func (w *world) Closed() bool                { w.mu.Lock(); defer w.mu.Unlock(); return w.closed }
func (w *world) Configuring() bool           { return w.configuring }
func (w *world) Fresh() bool                 { return w.fresh }
func (w *world) Fence() *connector.FenceRecovery {
	return &connector.FenceRecovery{Status: "reconciled"}
}
func (w *world) Resources(ctx context.Context) (client.TunnelResources, error) {
	err := w.port("resources")
	w.resourcesEnded = ctx.Err()
	// An ended read fails, as the real one does.
	return client.TunnelResources{Executable: "/run", Directory: cmp.Or(w.directory, "/code")}, errors.Join(err, ctx.Err())
}

func (w *world) runtime(t *testing.T) *connector.Runtime {
	t.Helper()
	held, err := settings.Held(w.Current(nil))
	if err != nil {
		t.Fatal(err)
	}
	return held.Connector.Runtime
}

func TestWithdrawWithNothingUnderWayIsSettled(t *testing.T) {
	_, s := newWorld(t, "stopped")
	result, err := s.Withdraw(context.Background(), WithdrawCommand{})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-result.Settled:
	default:
		t.Fatal("nothing is under way")
	}
}

// A Stop may come before the reservation or the slot is taken. The attempt it
// finds there is cancelled, and Settled closes only after it ended.
func TestAWithdrawalBeforeAdmissionEndsTheAttempt(t *testing.T) {
	start := func(command StartCommand) func(*testing.T, *Service, Transport) Outcome {
		return func(t *testing.T, s *Service, _ Transport) Outcome { return run(t, s, command) }
	}
	recover := func(t *testing.T, s *Service, original Transport) Outcome {
		return recovery(t, s, RecoverCommand{Original: original}).Outcome
	}
	for name, c := range map[string]struct {
		during string
		held   bool
		run    func(*testing.T, *Service, Transport) Outcome
	}{
		"a start at its reservation":    {"hold", false, start(StartCommand{Intent: connector.RepairByOwner})},
		"a start at its slot":           {"claim", false, start(StartCommand{Intent: connector.RepairByOwner})},
		"a held start":                  {"held", true, start(StartCommand{Intent: connector.RepairWithKey})},
		"a recovery at its first look":  {"held", false, recover},
		"a recovery at its reservation": {"hold", false, recover},
		"a recovery at its slot":        {"claim", false, recover},
	} {
		t.Run(name, func(t *testing.T) {
			w, s, original := lost(t)
			w.reserved, w.claimed = c.held, c.held
			var settled <-chan struct{}
			w.hooks[c.during] = func() {
				if settled != nil {
					return
				}
				result, err := s.Withdraw(context.Background(), WithdrawCommand{})
				if err != nil {
					t.Fatal(err)
				}
				settled = result.Settled
				select {
				case <-settled:
					t.Error("settled before the attempt ended")
				default:
				}
			}
			outcome := c.run(t, s, original)
			if settled == nil {
				t.Fatal("nothing was withdrawn", w.calls())
			}
			select {
			case <-settled:
			default:
				t.Error("not settled after the attempt ended")
			}
			// The original stop may be read; nothing is sent or written.
			sent := slices.DeleteFunc(w.calls(), func(event string) bool { return event == "original-stop" })
			if outcome.Status != Refused || len(sent) != 0 {
				t.Fatal(outcome.Status, outcome.Code, sent)
			}
			clear(w.hooks)
			w.reserved, w.claimed = false, false
			if later := run(t, s, StartCommand{Intent: connector.RepairByOwner}); later.Status != Done {
				t.Fatal("a later start is not admitted", later.Status, later.Code)
			}
		})
	}
}

// The limit question waits behind the session's work. A Stop withdraws the
// start and so ends the wait: nothing is stopped and nothing is opened.
func TestAWithdrawalEndsAWaitingLimitQuestion(t *testing.T) {
	w, s, _ := lost(t)
	w.hooks["limit"] = func() {
		if _, err := s.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
			t.Fatal(err)
		}
	}
	outcome := run(t, s, StartCommand{Intent: connector.RepairByOwner})
	if outcome.Status != Refused || outcome.Code != string(connector.RefusedStart) ||
		!w.running || len(w.orders) != 0 || len(w.opened) != 0 {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
}
