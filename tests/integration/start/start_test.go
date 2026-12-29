// The Go owner of the connector's start and recovery replays what the desktop
// did, as recorded in tests/fixtures/connector-start-cases.json by
// tests/integration/connector-start-cases.test.ts: every command must answer the
// same code, send and record in the same order and leave the same settings
// bytes. The settings owner and its file are the real ones; every other port is
// scripted by the row. One row was since edited by hand: the owner's start over
// an original stop is answered AUTHORITY_STOP_UNFINISHED.
package start_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tunneldomain "github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	owner "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	store "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
)

const (
	now     = "2026-10-04T09:00:00.000Z"
	shipped = "/controlled/app/tunnel-client"
	// The pin of the tunnel client the recorded desktop carried.
	shippedSHA = "6f1e8d5494d6c4d6c45cd4f6e07b5291459c0b23f4b8cd8266c7a64be3d9a2a0"
)

var (
	buildID = strings.Repeat("a", 64)
	started = strings.Repeat("f", 64)
)

type setup struct {
	Document                            string
	Running, Unresolved, Unheld, Closed bool
	SlotBusy, Reserved, Fresh           bool
	// FreshStart loads the settings as a fresh start of the core does, and
	// SaveFails fails the first write of that load. No row sets either.
	FreshStart, SaveFails bool `json:"-"`
}

type row struct {
	Name   string
	Text   string
	Op     string
	Setup  setup
	Ports  map[string]string
	During map[string]string
	Fail   map[string]string
	Crash  string
	R      string
	E      []string
	D      string
	A      *struct{ RequestID, OperationID, Outcome string }
	V      string
	Next   *struct{ R, D string }
}

// narrowed are the rows Go answers differently on purpose: a start that was sent
// is never told as one that may be repeated.
var narrowed = map[string]string{
	"is quit during start":        "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
	"is cancelled during start":   "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
	"is quit during runtime":      "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
	"is cancelled during runtime": "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
}

// alike are the rows Go answers as the desktop answers another one: a step that
// a Quit refused did nothing, as one that a cancellation refused, so no runtime
// is recorded for it.
var alike = map[string]string{"is quit during configure": "is cancelled during configure"}

// Closing changes nothing, and the rows do not list it.
func (tunnel) Closing(bool) {}

// sends are the calls after which a command may no longer answer refused.
var sends = []string{"begin-stop", "close-session", "receipt-clear", "open", "prepare", "configure", "doctor", "start"}

type death struct{}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// desktop is one process over one folder, scripted by one row.
type desktop struct {
	// The receipt calls this case never makes.
	repo.VerificationReceipt
	recovering bool
	t          *testing.T
	root       string
	row        row
	owner      *owner.Service
	service    *service.Service
	events     []string
	ids        int

	save, readback, unreadable bool
	closed, running            bool
	observing, resumable       bool
	slotHeld, reservationHeld  bool
	binding                    *wire.Binding
	stops                      int
}

func (d *desktop) id() string {
	d.ids++
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", d.ids)
}

// note records one call, lets what happens during it happen and answers how the
// port behaves.
func (d *desktop) note(event, detail string) string {
	recorded := event
	if detail != "" {
		recorded += ":" + detail
	}
	d.events = append(d.events, recorded)
	d.meanwhile(event)
	return d.row.Ports[event]
}

func (d *desktop) meanwhile(event string) {
	if d.row.Crash == event {
		panic(death{})
	}
	switch d.row.During[event] {
	case "cancel":
		_, err := d.service.Withdraw(context.Background(), service.WithdrawCommand{})
		must(d.t, err)
	case "close":
		d.closed = true
	case "sleep":
		d.observing = false
	case "sleep-forever":
		d.observing, d.resumable = false, false
	case "edit":
		value, err := document.Decode([]byte(`{"openAtLaunch":"home","sidebarDefault":"full","activityDetail":"technical"}`))
		must(d.t, err)
		general, _ := value.(*document.Object)
		result, err := d.owner.Change(context.Background(), owner.ChangeCommand{Edit: settings.General(general)})
		must(d.t, err)
		if result.Status != owner.Done {
			d.t.Fatal("the other write was not made", result.Code)
		}
	}
}

func (d *desktop) port(event string) error {
	if d.note(event, "") == "fail" {
		return errors.New("SYNTHETIC_PORT_FAILURE")
	}
	return nil
}

// documents is the real store with the failures a row recorded.
type documents struct {
	*store.File
	d *desktop
}

func (s documents) Save(next *document.Object, fence repo.DocumentFence) (attempted bool, err error) {
	// The process dies with the write made and nothing done after it.
	defer func() {
		if s.d.row.Crash == "saved" && attempted && err == nil {
			panic(death{})
		}
	}()
	if s.d.save {
		s.d.save = false
		return false, errors.New("SYNTHETIC_SAVE_FAILURE")
	}
	attempted, err = s.File.Save(next, fence)
	if s.d.readback && attempted && err == nil {
		s.d.readback, s.d.unreadable = false, true
	}
	return attempted, err
}

func (s documents) Load() (*document.Object, error) {
	if s.d.unreadable {
		s.d.unreadable = false
		return nil, errors.New("SYNTHETIC_READBACK_FAILURE")
	}
	return s.File.Load()
}

// records notes each change of the connector record and arms its fault.
type records struct {
	owner.Starts
	d *desktop
}

func (r records) record(event, detail string, change func() connector.Recorded) connector.Recorded {
	recorded := event
	if detail != "" {
		recorded += ":" + detail
	}
	r.d.events = append(r.d.events, recorded)
	switch r.d.row.Fail[event] {
	case "save":
		r.d.save = true
	case "readback":
		r.d.readback = true
	}
	answer := change()
	r.d.meanwhile(event)
	return answer
}

func (r records) Stopped(ctx context.Context, stop connector.Stop, at time.Time) connector.Recorded {
	return r.record("stopped", string(stop.Refusal), func() connector.Recorded { return r.Starts.Stopped(ctx, stop, at) })
}
func (r records) Runtime(ctx context.Context, seen connector.RuntimeObservation, at time.Time) connector.Recorded {
	return r.record("runtime", string(seen.State), func() connector.Recorded { return r.Starts.Runtime(ctx, seen, at) })
}
func (r records) Challenge(ctx context.Context, request connector.ChallengeRequest, at time.Time) connector.Recorded {
	return r.record("challenge", "", func() connector.Recorded { return r.Starts.Challenge(ctx, request, at) })
}
func (r records) CredentialMissing(ctx context.Context) connector.Recorded {
	return r.record("credential", "", func() connector.Recorded { return r.Starts.CredentialMissing(ctx) })
}
func (r records) App(ctx context.Context, selection connector.AppSelection) connector.Recorded {
	return r.record("app", "", func() connector.Recorded { return r.Starts.App(ctx, selection) })
}
func (r records) Client(ctx context.Context, selection connector.ClientSelection, at time.Time) connector.Recorded {
	return r.record("client", "", func() connector.Recorded { return r.Starts.Client(ctx, selection, at) })
}

// The reservation and the slot.

func (d *desktop) HoldStart(context.Context) (func(), bool) {
	if d.reservationHeld {
		return nil, false
	}
	d.reservationHeld = true
	return func() { d.reservationHeld = false }, true
}
func (d *desktop) Held(context.Context) bool   { return d.reservationHeld }
func (d *desktop) Stands(context.Context) bool { return d.reservationHeld }

func (d *desktop) Claim() (func(), bool) {
	if d.slotHeld {
		return nil, false
	}
	d.slotHeld = true
	return func() { d.slotHeld = false }, true
}
func (d *desktop) Busy() bool    { return d.slotHeld }
func (d *desktop) Claimed() bool { return d.slotHeld }
func (d *desktop) EndChecks()    {}

// The stop journal and the lifecycle.

func (d *desktop) Status(context.Context) (journal.StopLedger, error) {
	switch d.note("original-stop", "") {
	case "restricted":
		return journal.StopLedger{Entries: []journal.StopEntry{{}}}, nil
	case "unreadable":
		return journal.StopLedger{}, errors.New("SYNTHETIC_UNREADABLE")
	}
	return journal.StopLedger{}, nil
}
func (d *desktop) ForgetReleasedStop(context.Context) error { return nil }

func (d *desktop) Revision(context.Context) (connector.StartRevision, error) {
	return connector.StartRevision{Lifetime: "host", Stop: d.stops}, nil
}
func (d *desktop) Prepare(_ context.Context, _ string, seen connector.StartRevision) error {
	how := d.note("prepare", "")
	if seen.Stop != d.stops {
		how = "stopped"
	}
	switch how {
	case "":
		return nil
	case "stopped":
		return failure.New(failure.Refused, "COMPUTER_MCP_PREPARATION_STOPPED")
	}
	return errors.New("SYNTHETIC_PORT_FAILURE")
}

// A start asks too, which the desktop does not: only a recovery's question is in
// the rows.
func (d *desktop) HasUnconfirmedStop(context.Context) (bool, error) {
	if !d.recovering {
		return false, nil
	}
	return d.note("unconfirmed", "") == "pending", nil
}
func (d *desktop) BeginStop(ctx context.Context) (connector.StartRevision, error) {
	d.stops++
	revision, _ := d.Revision(ctx)
	return revision, d.port("begin-stop")
}
func (d *desktop) WaitForStop(context.Context) error { return d.port("wait-stop") }
func (d *desktop) ConfirmStop(_ context.Context, seen connector.StartRevision) error {
	err := d.port("confirm-stop")
	if seen.Stop != d.stops {
		return errors.New("SYNTHETIC_NEWER_STOP")
	}
	return err
}

// The session.

type session struct{ d *desktop }

func (s session) Open(_ context.Context, request capability.OpenRequest) (capability.Opened, error) {
	d := s.d
	detail := request.IntentDigest[:16] + "/" + request.ChallengeSHA256[:16]
	if request.RecoveryFrom != nil {
		detail += "/from"
	}
	switch how := d.note("open", detail); how {
	case "":
	case "refused":
		return capability.Opened{}, &connector.OpenError{Code: "connector_open_refused_before_publication", Classified: true}
	case "lost":
		return capability.Opened{}, &connector.OpenError{Code: "connector_open_unconfirmed", Unknown: true}
	default:
		return capability.Opened{}, &connector.OpenError{Code: how}
	}
	d.binding = &wire.Binding{BuildID: buildID, ProfileID: "profile", BackendGeneration: "successor",
		RuntimeID: request.RuntimeID, ConnectorGeneration: "1"}
	return capability.Opened{LaunchFile: "/controlled/launch/computer-go-launch.json", LaunchSHA256: buildID}, nil
}

func (s session) Binding() (wire.Binding, bool) {
	if s.d.binding == nil {
		return wire.Binding{}, false
	}
	return *s.d.binding, true
}
func (session) LimitReached(context.Context) (time.Time, bool) { return time.Time{}, false }

func (s session) Last() connector.Session {
	binding, open := s.Binding()
	return connector.Session{Binding: binding, Open: open}
}

func (s session) Close(context.Context, capability.CloseOrder) (connector.Closure, error) {
	d := s.d
	how := d.note("close-session", "")
	if how == "fail" {
		return connector.Closure{}, errors.New("SYNTHETIC_PORT_FAILURE")
	}
	closure := connector.Closure{}
	if how != "nothing" && d.binding != nil {
		closure = connector.Closure{Closed: true, Binding: *d.binding, Recovery: "settled"}
		if how == "crossed" {
			closure.Binding.BackendGeneration = "other"
		}
		if disposition := d.row.Ports["recovery"]; disposition != "" {
			closure.Recovery = disposition
		}
	}
	d.binding = nil
	return closure, nil
}

// The tunnel client.

type tunnel struct{ d *desktop }

func (c tunnel) Probe(context.Context, tunneldomain.Selection) (*tunneldomain.Probed, error) {
	switch how := c.d.note("probe", ""); how {
	case "":
	case "then-running":
		c.d.running = true
	default:
		return nil, failure.New(failure.Refused, how)
	}
	return &tunneldomain.Probed{Executable: tunneldomain.Executable{Path: shipped, SHA256: shippedSHA}, Version: "1.2.3"}, nil
}

func (c tunnel) Verify(context.Context, tunneldomain.Executable) error {
	if how := c.d.note("verify", ""); how != "" {
		return failure.New(failure.Refused, how)
	}
	return nil
}

var (
	errRefused     = failure.New(failure.Refused, "SYNTHETIC_REFUSED")
	errLost        = failure.New(failure.Unknown, "SYNTHETIC_LOST")
	errWithdrawn   = failure.New(failure.Refused, "CONNECTOR_ADMISSION_WITHDRAWN")
	errInterrupted = failure.New(failure.Unknown, "CONNECTOR_ADMISSION_WITHDRAWN")
)

func (c tunnel) Configure(ctx context.Context, configuration client.TunnelConfiguration) error {
	switch c.d.note("configure", "") {
	case "unknown":
		return errLost
	case "refused":
		return errRefused
	}
	if configuration.Check(ctx) != nil || configuration.Confirm(ctx) != nil {
		return errWithdrawn
	}
	return nil
}

func (c tunnel) Doctor(context.Context, client.TunnelDoctor) error { return c.d.port("doctor") }

// Start asks as the tunnel owner does: Confirm before the attempt, Check while
// it waits.
func (c tunnel) Start(ctx context.Context, start client.TunnelStart) (*client.TunnelStarted, error) {
	d := c.d
	if start.Confirm(ctx) != nil {
		return nil, errWithdrawn
	}
	how := d.note("start", fmt.Sprintf("%d/%d", start.ConnectorGeneration, start.ComputerGeneration))
	if how == "refused" {
		return nil, errRefused
	}
	outcome := client.TunnelReady
	switch how {
	case "unreachable":
		outcome = client.TunnelUnreachable
	case "unknown":
		outcome = client.TunnelUnknown
	}
	d.running = outcome != client.TunnelUnreachable
	if start.Check(ctx) != nil {
		return nil, errInterrupted
	}
	return &client.TunnelStarted{Outcome: outcome, RuntimeGeneration: started}, nil
}

func (c tunnel) Stop() error {
	err := c.d.port("tunnel-stop")
	if err == nil {
		c.d.running = false
	}
	return err
}

func (c tunnel) State() tunneldomain.State {
	return tunneldomain.State{Running: c.d.running, Unresolved: c.d.row.Setup.Unresolved}
}

// The key file, the receipt and the desktop's own facts.

func (d *desktop) Reference(context.Context) (string, bool, error) {
	switch d.note("key", "") {
	case "":
		return "file:/controlled/key/control-plane-api-key", true, nil
	case "missing":
		return "", false, nil
	}
	return "", false, errors.New("SYNTHETIC_KEY_FAILURE")
}

func (d *desktop) Clear(context.Context) error { return d.port("receipt-clear") }

func (d *desktop) Closed() bool      { return d.closed }
func (d *desktop) Quitting() bool    { return false }
func (d *desktop) Configuring() bool { return false }
func (d *desktop) Fresh() bool       { return d.row.Setup.Fresh }
func (d *desktop) Fence() *connector.FenceRecovery {
	if d.row.Setup.Unheld {
		return &connector.FenceRecovery{Status: "kept", Code: "EXECUTION_FENCE_UNRECONCILED"}
	}
	return &connector.FenceRecovery{Status: "reconciled"}
}
func (d *desktop) Resources(context.Context) (client.TunnelResources, error) {
	return client.TunnelResources{Executable: "/controlled/Farol", Directory: "/controlled/resources"},
		d.port("resources")
}

func (d *desktop) state() string { return filepath.Join(d.root, "config.json") }

func (d *desktop) digest() string {
	raw, err := os.ReadFile(d.state())
	must(d.t, err)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:16]
}

// compose builds one process over the folder.
func compose(t *testing.T, root string, script row) *desktop {
	t.Helper()
	d := &desktop{t: t, root: root, row: script, observing: true, resumable: true,
		closed: script.Setup.Closed, running: script.Setup.Running,
		slotHeld: script.Setup.SlotBusy, reservationHeld: script.Setup.Reserved, save: script.Setup.SaveFails}
	file, err := store.Open(root)
	must(t, err)
	d.owner = owner.New(owner.Dependencies{Documents: documents{file, d}, NewID: d.id})
	_, err = d.owner.Initialize(context.Background(), owner.InitializeCommand{Fresh: script.Setup.FreshStart})
	must(t, err)
	at, err := time.Parse(time.RFC3339, now)
	must(t, err)
	d.ids = 0
	d.service = service.New(service.Dependencies{
		Records:     records{owner.Starts{Settings: d.owner}, d},
		Reservation: d, Slot: d, Stops: d, Lifecycle: d, Session: session{d}, Tunnel: tunnel{d},
		Keys: d, Receipts: d, Desktop: d, Log: unlogged{},
		Shipped: func() *tunneldomain.Executable {
			return &tunneldomain.Executable{Path: shipped, SHA256: shippedSHA}
		},
		BuildID: buildID, Now: func() time.Time { return at }, NewID: d.id,
	})
	return d
}

func open(t *testing.T, script row, text string) *desktop {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.Chmod(root, 0o700))
	must(t, os.WriteFile(filepath.Join(root, "config.json"), []byte(text), 0o600))
	d := compose(t, root, script)
	var held struct {
		Connectors struct{ SecureMcp struct{ Generation uint64 } }
	}
	must(t, json.Unmarshal([]byte(text), &held))
	d.binding = &wire.Binding{BuildID: buildID, ProfileID: "profile", BackendGeneration: "backend",
		RuntimeID:           "00000000-0000-4000-8000-000000000999",
		ConnectorGeneration: fmt.Sprint(held.Connectors.SecureMcp.Generation)}
	return d
}

// run answers the row's command; a recovery is of the transport that was
// captured before anything happened.
func (d *desktop) run(op string) (outcome service.Outcome) {
	ctx := context.Background()
	d.recovering = op == "recover"
	if d.recovering {
		snapshot, err := d.owner.Snapshot(ctx, owner.SnapshotQuery{})
		must(d.t, err)
		held, err := settings.Held(snapshot.Document)
		must(d.t, err)
		result, err := d.service.Recover(ctx, service.RecoverCommand{
			Original: service.Transport{Binding: *d.binding, Revision: held.Revision,
				ComputerGeneration: held.Computer.Generation, ConnectorGeneration: held.Connector.Generation,
				RuntimeGeneration: held.Connector.Runtime.RuntimeGeneration},
			Observed: func() bool { return d.observing },
			Resumed: func(context.Context) func() bool {
				if !d.resumable {
					return nil
				}
				return func() bool { return true }
			},
		})
		must(d.t, err)
		return result.Outcome
	}
	intent := connector.StartByOwner
	switch op {
	case "repair":
		intent = connector.RepairByOwner
	case "resume":
		intent = connector.ResumeAtLaunch
	case "held":
		intent = connector.StartWithKey
	}
	command := service.StartCommand{Intent: intent}
	if intent.Reserved() {
		d.slotHeld, d.reservationHeld = true, true
	}
	result, err := d.service.Start(ctx, command)
	must(d.t, err)
	return result.Outcome
}

func (d *desktop) dies(op string) (died bool) {
	defer func() {
		if caught := recover(); caught != nil {
			if _, expected := caught.(death); !expected {
				panic(caught)
			}
			died = true
		}
	}()
	d.run(op)
	return false
}

func answered(outcome service.Outcome) string {
	if outcome.Status == service.Done {
		return "ok"
	}
	return outcome.Code
}

func fixture(t *testing.T) (map[string]string, []row) {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/connector-start-cases.json")
	must(t, err)
	var table struct {
		Schema string
		Cases  []row
	}
	must(t, json.Unmarshal(raw, &table))
	if table.Schema != "connector-start-cases/1" {
		t.Fatal("another table", table.Schema)
	}
	texts, rows := map[string]string{}, []row{}
	for _, c := range table.Cases {
		if c.Text != "" {
			texts[strings.TrimPrefix(c.Name, "document ")] = c.Text
			continue
		}
		rows = append(rows, c)
	}
	if len(texts) == 0 || len(rows) == 0 {
		t.Fatal("an empty table")
	}
	return texts, rows
}

func TestConnectorStartRows(t *testing.T) {
	texts, rows := fixture(t)
	named := map[string]row{}
	for _, c := range rows {
		named[c.Name] = c
	}
	for _, c := range rows {
		t.Run(c.Name, func(t *testing.T) {
			if other := alike[c.Name]; other != "" {
				c.R, c.E, c.D = named[other].R, named[other].E, named[other].D
			}
			d := open(t, c, texts[c.Setup.Document])
			before := d.digest()
			if c.Crash != "" {
				if !d.dies(c.Op) {
					t.Fatal("the process did not die", d.events)
				}
				d.same(c.E, c.D)
				// The next process: nothing of the dead one is there.
				next := compose(t, d.root, row{})
				outcome := next.run("start")
				if answered(outcome) != c.Next.R || next.digest() != c.Next.D {
					t.Fatalf("the next start answered %s %s, not %s %s: %v",
						answered(outcome), next.digest(), c.Next.R, c.Next.D, next.events)
				}
				return
			}
			outcome := d.run(c.Op)
			want := c.R
			if narrowed[c.Name] != "" {
				want = narrowed[c.Name]
			}
			if answered(outcome) != want {
				t.Fatalf("answered %s (%d), not %s: %v", answered(outcome), outcome.Status, want, d.events)
			}
			d.same(c.E, c.D)
			// Refused says that nothing was sent or written.
			if outcome.Status == service.Refused {
				sent := slices.ContainsFunc(d.events, func(event string) bool {
					name, _, _ := strings.Cut(event, ":")
					return slices.Contains(sends, name)
				})
				if sent || d.digest() != before {
					t.Fatal("refused after an effect", d.events)
				}
			}
			switch {
			case (c.A == nil) != (outcome.Attempt == nil):
				t.Fatalf("attempt %+v, not %+v", outcome.Attempt, c.A)
			case c.A != nil && *outcome.Attempt != service.Attempt{
				RequestID: c.A.RequestID, OperationID: c.A.OperationID, Unknown: c.A.Outcome == "unknown"}:
				t.Fatalf("attempt %+v, not %+v", outcome.Attempt, c.A)
			}
			ready := ""
			if outcome.Evidence != nil {
				ready = outcome.Evidence.RuntimeGeneration
			}
			if ready != c.V {
				t.Fatalf("runtime %q, not %q", ready, c.V)
			}
		})
	}
}

func (d *desktop) same(events []string, digest string) {
	d.t.Helper()
	if !slices.Equal(d.events, events) && !(len(d.events) == 0 && len(events) == 0) {
		d.t.Fatalf("called\n%v\nnot\n%v", d.events, events)
	}
	if d.digest() != digest {
		raw, err := os.ReadFile(d.state())
		must(d.t, err)
		d.t.Fatalf("left %s, not %s:\n%s", d.digest(), digest, raw)
	}
}

// unlogged drops the rows of the operations log, which no recorded row holds.
type unlogged struct{}

func (unlogged) Begin(context.Context, capability.ConnectorOperation) func(context.Context, capability.ConnectorEnd) {
	return func(context.Context, capability.ConnectorEnd) {}
}
func (unlogged) Sampled(context.Context, capability.ConnectorSample) {}
