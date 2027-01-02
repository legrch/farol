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

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	startcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/start"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	"github.com/legrch/farol/tests/support/changes"
	"github.com/legrch/farol/tests/support/settingsfixture"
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
	Document   string
	Running    bool
	Unresolved bool
	Unheld     bool
	Closed     bool
	SlotBusy   bool
	Reserved   bool
	Fresh      bool
	// FreshStart loads the settings as a fresh start of the core does, and
	// SaveFails fails the first write of that load. No row sets either.
	FreshStart bool `json:"-"`
	SaveFails  bool `json:"-"`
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
	A      *struct {
		RequestID   string
		OperationID string
		Outcome     string
	}
	V    string
	Next *struct {
		R string
		D string
	}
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
func (desktopTunnel) Closing(bool) {}

// sends are the calls after which a command may no longer answer refused.
var sends = []string{"begin-stop", "close-session", "open", "prepare", "configure", "doctor", "start"}

type death struct{}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// desktop is one process over one folder, scripted by one row.
type desktop struct {
	recovering bool
	t          *testing.T
	root       string
	row        row
	owner      *settingscap.Capability
	service    *startcap.Capability
	events     []string
	ids        int

	save            bool
	readback        bool
	unreadable      bool
	closed          bool
	running         bool
	slotHeld        bool
	reservationHeld bool
	// cancel ends the context of the command that runs.
	cancel  context.CancelFunc
	binding *identity.Binding
	stops   int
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
		d.cancel()
	case "close":
		d.closed = true
	case "sleep":
		d.service.Signal(context.Background(), capabilityport.ConnectionSuspended)
		d.service.Signal(context.Background(), capabilityport.ConnectionResumed)
	case "sleep-forever":
		d.service.Signal(context.Background(), capabilityport.ConnectionChanging)
	case "edit":
		value, err := document.Decode([]byte(`{"openAtLaunch":"home","sidebarDefault":"full","activityDetail":"technical"}`))
		must(d.t, err)
		general, _ := value.(*document.Object)
		result := d.owner.Change(context.Background(), request.Change{Edit: settings.General(general)})
		must(d.t, err)
		if result.Status != settingscap.Done {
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
	*settingsrepo.Repo
	d *desktop
}

func (s documents) SaveDocument(p repoport.SaveDocumentParams) (attempted bool, err error) {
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
	attempted, err = s.Repo.SaveDocument(p)
	if s.d.readback && attempted && err == nil {
		s.d.readback, s.d.unreadable = false, true
	}
	return attempted, err
}

func (s documents) LoadDocument() (*document.Object, error) {
	if s.d.unreadable {
		s.d.unreadable = false
		return nil, errors.New("SYNTHETIC_READBACK_FAILURE")
	}
	return s.Repo.LoadDocument()
}

// records notes each change of the connector record and arms its fault.
type records struct {
	capabilityport.StartRecords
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

// named is the event of a record and what it says: the runtime's state, or the
// refusal a stop leaves behind, as the change shows it over the document.
func (r records) named(ctx context.Context, change request.Change) (string, string) {
	after := func() *document.Object {
		next, err := changes.Over(change, r.Current(ctx))
		if err != nil {
			r.d.t.Error(change.Kind, "cannot be applied:", err)
			return document.New()
		}
		return next
	}
	switch change.Kind {
	case "publishStop":
		if next := after(); next.Text("setup.connect.needsAction") != "" {
			return "stopped", next.Text("setup.connect.unavailable")
		}
		return "stopped", ""
	case "observeRuntime":
		return "runtime", after().Text("connectors.secureMcp.runtime.state")
	}
	return map[string]string{
		"recordCredential": "credential",
		"selectApp":        "app",
		"selectClient":     "client",
	}[change.Kind], ""
}

func (r records) Record(ctx context.Context, change request.Change) connector.Recorded {
	event, detail := r.named(ctx, change)
	return r.record(event, detail, func() connector.Recorded { return r.StartRecords.Record(ctx, change) })
}

// The reservation and the slot.

func (d *desktop) HoldStart(context.Context) func() {
	if d.reservationHeld {
		return nil
	}
	d.reservationHeld = true
	return func() { d.reservationHeld = false }
}
func (d *desktop) Held(context.Context) bool   { return d.reservationHeld }
func (d *desktop) Stands(context.Context) bool { return d.reservationHeld }

func (d *desktop) Claim() func() {
	if d.slotHeld {
		return nil
	}
	d.slotHeld = true
	return func() { d.slotHeld = false }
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
	return connector.StartRevision{
		Lifetime: "host",
		Stop:     d.stops,
	}, nil
}
func (d *desktop) Prepare(_ context.Context, params capabilityport.LifecyclePrepareParams) error {
	seen := params.Seen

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

type session struct {
	d *desktop
}

func (s session) Open(_ context.Context, asked capabilityport.StartSessionOpenParams) (capabilityport.Opened, error) {
	d := s.d
	detail := asked.IntentDigest[:16]
	if asked.RecoveryFrom != nil {
		detail += "/from"
	}
	switch how := d.note("open", detail); how {
	case "":
	case "refused":
		return capabilityport.Opened{}, &domain.OpenError{
			Code:       "connector_open_refused_before_publication",
			Classified: true,
		}
	case "lost":
		return capabilityport.Opened{}, &domain.OpenError{
			Code:    "connector_open_unconfirmed",
			Unknown: true,
		}
	default:
		return capabilityport.Opened{}, &domain.OpenError{Code: how}
	}
	d.binding = &identity.Binding{
		BuildID:             buildID,
		ProfileID:           "profile",
		BackendGeneration:   "successor",
		RuntimeID:           asked.RuntimeID,
		ConnectorGeneration: "1",
	}
	return capabilityport.Opened{
		LaunchFile:   "/controlled/launch/computer-go-launch.json",
		LaunchSHA256: buildID,
	}, nil
}

func (s session) Binding() *identity.Binding {
	if s.d.binding == nil {
		return nil
	}
	binding := *s.d.binding
	return &binding
}
func (session) LimitReached(context.Context) *time.Time { return nil }

func (s session) Last() connector.Session {
	binding := s.Binding()
	if binding == nil {
		return connector.Session{}
	}
	return connector.Session{
		Binding: *binding,
		Open:    true,
	}
}

func (s session) Close(context.Context, capabilityport.CloseOrder) (connector.Closure, error) {
	d := s.d
	how := d.note("close-session", "")
	if how == "fail" {
		return connector.Closure{}, errors.New("SYNTHETIC_PORT_FAILURE")
	}
	closure := connector.Closure{}
	if how != "nothing" && d.binding != nil {
		closure = connector.Closure{
			Closed:   true,
			Binding:  *d.binding,
			Recovery: "settled",
		}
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

type desktopTunnel struct {
	d *desktop
}

func (c desktopTunnel) Probe(context.Context, tunnel.Selection) (*tunnel.Probed, error) {
	switch how := c.d.note("probe", ""); how {
	case "":
	case "then-running":
		c.d.running = true
	default:
		return nil, failure.New(failure.Refused, how)
	}
	return &tunnel.Probed{
		Executable: tunnel.Executable{
			Path:   shipped,
			SHA256: shippedSHA,
		},
		Version: "1.2.3",
	}, nil
}

func (c desktopTunnel) Verify(context.Context, tunnel.Executable) error {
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

func (c desktopTunnel) Configure(ctx context.Context, configuration clientport.TunnelConfiguration) error {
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

func (c desktopTunnel) Doctor(context.Context, clientport.TunnelDoctor) error {
	return c.d.port("doctor")
}

// Start asks as the tunnel owner does: Confirm before the attempt, Check while
// it waits.
func (c desktopTunnel) Start(ctx context.Context, asked clientport.TunnelStart) (*clientport.TunnelStarted, error) {
	d := c.d
	if asked.Confirm(ctx) != nil {
		return nil, errWithdrawn
	}
	how := d.note("start", fmt.Sprintf("%d/%d", asked.ConnectorGeneration, asked.ComputerGeneration))
	if how == "refused" {
		return nil, errRefused
	}
	outcome := clientport.TunnelReady
	switch how {
	case "unreachable":
		outcome = clientport.TunnelUnreachable
	case "unknown":
		outcome = clientport.TunnelUnknown
	}
	d.running = outcome != clientport.TunnelUnreachable
	if asked.Check(ctx) != nil {
		return nil, errInterrupted
	}
	return &clientport.TunnelStarted{
		Outcome:           outcome,
		RuntimeGeneration: started,
	}, nil
}

func (c desktopTunnel) Stop() error {
	err := c.d.port("tunnel-stop")
	if err == nil {
		c.d.running = false
	}
	return err
}

func (c desktopTunnel) State() tunnel.State {
	return tunnel.State{
		Running:    c.d.running,
		Unresolved: c.d.row.Setup.Unresolved,
	}
}

// The key file and the desktop's own facts.

func (d *desktop) Reference(context.Context) (*string, error) {
	switch d.note("key", "") {
	case "":
		reference := "file:/controlled/key/control-plane-api-key"
		return &reference, nil
	case "missing":
		return nil, nil
	}
	return nil, errors.New("SYNTHETIC_KEY_FAILURE")
}

func (d *desktop) Quitting() bool { return false }
func (d *desktop) Facts() host.Facts {
	return host.Facts{
		Closed: d.closed,
		Fresh:  d.row.Setup.Fresh,
	}
}
func (d *desktop) Fence() *connector.FenceRecovery {
	if d.row.Setup.Unheld {
		return &connector.FenceRecovery{
			Status: "kept",
			Code:   "EXECUTION_FENCE_UNRECONCILED",
		}
	}
	return &connector.FenceRecovery{Status: "reconciled"}
}
func (d *desktop) Resources(context.Context) (clientport.TunnelResources, error) {
	return clientport.TunnelResources{
			Executable: "/controlled/Farol",
			Directory:  "/controlled/resources",
		},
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
	d := &desktop{
		t:               t,
		root:            root,
		row:             script,
		closed:          script.Setup.Closed,
		running:         script.Setup.Running,
		slotHeld:        script.Setup.SlotBusy,
		reservationHeld: script.Setup.Reserved,
		save:            script.Setup.SaveFails,
	}
	file, err := settingsrepo.Open(root)
	must(t, err)
	d.owner = settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:   buildID,
		Documents: documents{file, d},
		IDs:       fixtureIDs(d.id),
	}))
	_ = d.owner.Initialize(context.Background(), script.Setup.FreshStart)
	must(t, err)
	at, err := time.Parse(time.RFC3339, now)
	must(t, err)
	d.ids = 0
	d.service = startcap.New(startcap.Deps{
		Records:     records{d.owner, d},
		Reservation: d,
		Slot:        d,
		Stops:       d,
		Lifecycle:   d,
		Session:     session{d},
		Tunnel:      desktopTunnel{d},
		Keys:        d,
		Desktop:     d,
		Recovery:    d,
		Root:        unidentified{},
		Log:         unlogged{},
		RowIDs:      fixtureIDs(func() string { return "row" }),
		Shipped: carried{client: &tunnel.Executable{
			Path:   shipped,
			SHA256: shippedSHA,
		}},
		BuildID: buildID,
		Now:     func() time.Time { return at },
		IDs:     fixtureIDs(d.id),
		Samples: d,
		Waits:   cancelledWait{},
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
		Connectors struct {
			SecureMcp struct {
				Generation uint64
			}
		}
	}
	must(t, json.Unmarshal([]byte(text), &held))
	d.binding = &identity.Binding{
		BuildID:             buildID,
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "00000000-0000-4000-8000-000000000999",
		ConnectorGeneration: fmt.Sprint(held.Connectors.SecureMcp.Generation),
	}
	return d
}

// Sample answers that the transport is lost, which a recovery acts on at once.
func (d *desktop) Sample(context.Context, string) *connector.Verdict {
	sample := connector.Verdict(connector.TransportExited)
	return &sample
}

// recovered is the report's code of a recovery that opened anew.
const recovered = "recovered_attachment_check_needed"

// run answers the row's command; a recovery is the one that a look at the lost
// transport runs. Its report tells the code alone: no status, attempt or
// runtime, and none where nothing was captured.
func (d *desktop) run(op string) (outcome capabilityport.ConnectionAnswer) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.cancel = cancel
	d.recovering = op == "recover"
	if d.recovering {
		for _, report := range d.service.Observe(ctx) {
			outcome.Code = report.Code
			if report.Code == recovered {
				outcome.Status, outcome.Code = connector.RecordDone, ""
			}
		}
		return outcome
	}
	var asked capabilityport.ConnectionStart
	switch op {
	case "repair":
		asked.Repair = true
	case "resume":
		asked.Resume = true
	case "held":
		asked.Held = true
		d.slotHeld, d.reservationHeld = true, true
	}
	return d.service.Start(ctx, asked)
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

func answered(outcome capabilityport.ConnectionAnswer) string {
	if outcome.Status == connector.RecordDone {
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
			if outcome.Status == connector.RecordRefused {
				sent := slices.ContainsFunc(d.events, func(event string) bool {
					name, _, _ := strings.Cut(event, ":")
					return slices.Contains(sends, name)
				})
				if sent || d.digest() != before {
					t.Fatal("refused after an effect", d.events)
				}
			}
			// A recovery's report carries neither an attempt nor a runtime.
			if c.Op == "recover" {
				return
			}
			switch {
			case (c.A == nil) != (outcome.Attempt == nil):
				t.Fatalf("attempt %+v, not %+v", outcome.Attempt, c.A)
			case c.A != nil && *outcome.Attempt != connection.Attempt{
				RequestID:   c.A.RequestID,
				OperationID: c.A.OperationID,
				Unknown:     c.A.Outcome == "unknown",
			}:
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

func (unlogged) Write(context.Context, audit.Own) {}

type fixtureIDs func() string

func (f fixtureIDs) NewID() string {
	return f()
}

type carried struct {
	client *tunnel.Executable
}

func (c carried) Facts() host.Facts {
	return host.Facts{Told: &host.Resources{Client: c.client}}
}

type cancelledWait struct{}

func (cancelledWait) Wait(ctx context.Context, _ time.Duration) error { return ctx.Err() }

// unidentified is a host that the desktop has not named: no client's lock is
// looked at.
type unidentified struct{}

func (unidentified) Root() *capabilityport.RootResult { return &capabilityport.RootResult{} }
