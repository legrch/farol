package resume_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	startcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/start"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

// memory is the settings file in memory.
type memory struct {
	saved  *document.Object
	broken bool
}

func (m *memory) LoadDocument() (*document.Object, error) {
	if m.broken {
		return nil, errors.New("input/output error")
	}
	return m.saved, nil
}

func (m *memory) SaveDocument(p repoport.SaveDocumentParams) (bool, error) {
	for _, check := range []func() error{p.Fence.BeforeWrite, p.Fence.BeforePublication} {
		if check != nil {
			if err := check(); err != nil {
				return false, err
			}
		}
	}
	m.saved = p.Document
	return true, nil
}

func (m *memory) ReplaceDocument(repoport.ReplaceDocumentParams) repoport.DocumentWrite {
	return repoport.DocumentWrite{Written: document.NotWritten}
}

func (m *memory) FenceDocument()   {}
func (m *memory) CheckRoom() error { return nil }

// HasApproval says no approval was ever held: a first run.
func (m *memory) HasApproval(context.Context) (bool, error) { return false, nil }

// outside is what stands around the start owner: the lifecycle, the session,
// the tunnel and the desktop, all answering at once unless a test says
// otherwise; and the two real holds it is given.
type outside struct {
	reservation *reservationcap.Capability
	s           *slotcap.Capability

	running    bool
	unresolved bool
	stuck      bool
	pending    bool
	unsafe     bool
	binding    *identity.Binding
	// sending runs while the tunnel client is started.
	sending func()
}

// hold takes both holds, as the resume's drain does.
func (o *outside) hold(t *testing.T) {
	t.Helper()
	reserved := o.reservation.HoldStart(context.Background())
	claimed := o.s.Claim()
	if reserved == nil || claimed == nil {
		t.Fatal("a hold was taken")
	}
}
func (o *outside) Status(context.Context) (journal.StopLedger, error) {
	if o.pending {
		return journal.StopLedger{Entries: []journal.StopEntry{{}}}, nil
	}
	return journal.StopLedger{}, nil
}
func (o *outside) ForgetReleasedStop(context.Context) error { return nil }
func (o *outside) Revision(context.Context) (connector.StartRevision, error) {
	return connector.StartRevision{}, nil
}
func (o *outside) Prepare(context.Context, capabilityport.LifecyclePrepareParams) error { return nil }
func (o *outside) HasUnconfirmedStop(context.Context) (bool, error)                     { return false, nil }
func (o *outside) BeginStop(context.Context) (connector.StartRevision, error) {
	return connector.StartRevision{}, nil
}
func (o *outside) WaitForStop(context.Context) error { return nil }
func (o *outside) ConfirmStop(context.Context, connector.StartRevision) error {
	if o.stuck {
		return errors.New("synthetic")
	}
	return nil
}
func (o *outside) Open(_ context.Context, request capabilityport.StartSessionOpenParams) (capabilityport.Opened, error) {
	o.binding = &identity.Binding{
		BuildID:             strings.Repeat("a", 64),
		ProfileID:           "profile",
		BackendGeneration:   "successor",
		RuntimeID:           request.RuntimeID,
		ConnectorGeneration: "1",
	}
	return capabilityport.Opened{
		LaunchFile:   "/launch",
		LaunchSHA256: strings.Repeat("a", 64),
	}, nil
}
func (o *outside) Binding() *identity.Binding {
	if o.binding == nil {
		return nil
	}
	binding := *o.binding
	return &binding
}
func (o *outside) LimitReached(context.Context) *time.Time { return nil }
func (o *outside) Last() connector.Session {
	binding := o.Binding()
	if binding == nil {
		return connector.Session{}
	}
	return connector.Session{
		Binding: *binding,
		Open:    true,
	}
}
func (o *outside) Close(context.Context, capabilityport.CloseOrder) (connector.Closure, error) {
	return connector.Closure{}, nil
}
func (o *outside) Write(context.Context, audit.Own)                  {}
func (o *outside) Sample(context.Context, string) *connector.Verdict { return nil }
func (o *outside) Reference(context.Context) (*string, error) {
	reference := "file:/key"
	return &reference, nil
}
func (o *outside) Facts() host.Facts { return host.Facts{} }
func (o *outside) Fence() *connector.FenceRecovery {
	return &connector.FenceRecovery{Status: "reconciled"}
}
func (o *outside) Resources(context.Context) (clientport.TunnelResources, error) {
	return clientport.TunnelResources{
		Executable: "/run",
		Directory:  "/code",
	}, nil
}

type outsideTunnel struct {
	o *outside
}

func (c outsideTunnel) Probe(_ context.Context, selection tunnel.Selection) (*tunnel.Probed, error) {
	return &tunnel.Probed{
		Executable: *selection.Expected,
		Version:    "1.2.3",
	}, nil
}
func (c outsideTunnel) Verify(context.Context, tunnel.Executable) error {
	if c.o.unsafe {
		return errors.New("TUNNEL_CLIENT_EXECUTABLE_UNSAFE")
	}
	return nil
}
func (c outsideTunnel) Configure(ctx context.Context, configuration clientport.TunnelConfiguration) error {
	return errors.Join(configuration.Check(ctx), configuration.Confirm(ctx))
}
func (c outsideTunnel) Doctor(ctx context.Context, doctor clientport.TunnelDoctor) error {
	return doctor.Check(ctx)
}
func (c outsideTunnel) Start(ctx context.Context, begin clientport.TunnelStart) (*clientport.TunnelStarted, error) {
	if err := begin.Confirm(ctx); err != nil {
		return nil, err
	}
	c.o.running = true
	if c.o.sending != nil {
		c.o.sending()
	}
	return &clientport.TunnelStarted{
		Outcome:           clientport.TunnelReady,
		RuntimeGeneration: strings.Repeat("f", 64),
	}, nil
}
func (c outsideTunnel) Stop() error  { c.o.running = false; return nil }
func (c outsideTunnel) Closing(bool) {}
func (c outsideTunnel) State() tunnel.State {
	return tunnel.State{
		Running:    c.o.running,
		Unresolved: c.o.unresolved,
	}
}

// starts is the real start owner over the real settings owner and a stopped
// connection of the desktop's rows.
func starts(t *testing.T) (*startcap.Capability, *outside, *settingscap.Capability) {
	t.Helper()
	records := saved(t, "document stopped", strings.NewReplacer())
	c, around := startsOver(records, reservationcap.New(reservationcap.Deps{}), slotcap.New(&sync.Mutex{}))
	return c, around, records
}

// saved is the real settings owner over one of the desktop's rows, rewritten by
// the test.
func saved(t *testing.T, name string, edit *strings.Replacer) *settingscap.Capability {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/connector-start-cases.json")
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
	file := &memory{}
	for _, one := range table.Cases {
		if one.Name == name {
			value, err := document.Decode([]byte(edit.Replace(one.Text)))
			if err != nil {
				t.Fatal(err)
			}
			file.saved, _ = value.(*document.Object)
		}
	}
	owner := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:   "build",
		Documents: file,
		History:   file,
		IDs:       fixtureIDs(func() string { return workspaceID }),
	}))
	owner.Initialize(context.Background(), false)
	return owner
}

// startsOver is the real start owner over the records and the two holds of a
// test.
func startsOver(records *settingscap.Capability, holder *reservationcap.Capability, s *slotcap.Capability) (*startcap.Capability, *outside) {
	around := &outside{
		reservation: holder,
		s:           s,
	}
	service := startcap.New(startcap.Deps{
		Records:     records,
		Reservation: around.reservation,
		Slot:        around.s,
		Stops:       around,
		Lifecycle:   around,
		Session:     around,
		Tunnel:      outsideTunnel{around},
		Samples:     around,
		Keys:        around,
		Desktop:     around,
		Recovery:    around,
		Shipped:     unshipped{},
		Log:         around,
		RowIDs:      fixtureIDs(func() string { return "row" }),
		BuildID:     strings.Repeat("a", 64),
		Now:         func() time.Time { return time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC) },
		IDs:         fixtureIDs(func() string { return workspaceID }),
		Waits:       cancelledWait{},
	})
	return service, around
}

// holds is what of the connector's state the resume decides by.
type holds struct {
	Running    bool
	Unresolved bool
	Starting   bool
}

func held(state connector.Process) holds {
	return holds{state.Running, state.Unresolved, state.Starting}
}

func TestTheStartsAnswerAndStateArePassedOn(t *testing.T) {
	c, around, records := starts(t)
	if got := held(c.State()); got != (holds{}) {
		t.Fatalf("%+v", got)
	}
	var during holds
	around.sending = func() { during = held(c.State()) }
	answer := c.Start(context.Background(), capabilityport.ConnectionStart{})
	if answer.Status != connector.RecordDone || answer.Code != "" {
		t.Fatal(answer.Status, answer.Code)
	}
	if during != (holds{
		Running:  true,
		Starting: true,
	}) || held(c.State()) != (holds{Running: true}) {
		t.Fatalf("%+v %+v", during, held(c.State()))
	}
	if state := records.Current(context.Background()).Text("connectors.secureMcp.runtime.state"); state != "ready" {
		t.Fatal(state)
	}
	around.unresolved = true
	if !c.State().Unresolved {
		t.Fatal("an open effect was lost")
	}
}

func TestAStartOverATakenSlotIsRefused(t *testing.T) {
	c, around, _ := starts(t)
	if release := around.s.Claim(); release == nil {
		t.Fatal("the slot was taken")
	}
	answer := c.Start(context.Background(), capabilityport.ConnectionStart{})
	if answer.Status != connector.RecordRefused || answer.Code != "CONNECTOR_ALREADY_RUNNING" || around.running {
		t.Fatal(answer.Status, answer.Code)
	}
}

func TestRepairAndResumeReachTheStartAsAsked(t *testing.T) {
	ctx := context.Background()
	// Only a repair starts over a running connector.
	c, around, _ := starts(t)
	around.running = true
	if answer := c.Start(ctx, capabilityport.ConnectionStart{}); answer.Status != connector.RecordRefused {
		t.Fatal(answer.Status, answer.Code)
	}
	if answer := c.Start(ctx, capabilityport.ConnectionStart{Repair: true}); answer.Status != connector.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
	// Only an automatic start saves why a refused client left nothing running,
	// and after that record it is not told as a refusal.
	for resume, status := range map[bool]connector.RecordStatus{
		false: connector.RecordRefused,
		true:  connector.RecordUnknown,
	} {
		c, around, records := starts(t)
		around.unsafe = true
		before := records.Current(ctx).Count("revision")
		answer := c.Start(ctx, capabilityport.ConnectionStart{Resume: resume})
		if answer.Status != status || (records.Current(ctx).Count("revision") != before) != resume {
			t.Fatal(resume, answer.Status, answer.Code)
		}
	}
}

// Ending the caller's wait after the client was started is never a refusal, and
// what was sent is recorded before the answer.
func TestACancelledStartThatWasSentIsUnknownAndRecorded(t *testing.T) {
	c, around, records := starts(t)
	ctx, cancel := context.WithCancel(context.Background())
	around.sending = cancel
	answer := c.Start(ctx, capabilityport.ConnectionStart{})
	if answer.Status != connector.RecordUnknown || answer.Code != "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN" {
		t.Fatal(answer.Status, answer.Code)
	}
	if records.Current(context.Background()).At("connectors.secureMcp.runtime") == nil {
		t.Fatal("nothing was recorded")
	}
}

func TestStopAnswersTheClassOfTheDrain(t *testing.T) {
	ctx := context.Background()
	c, around, _ := starts(t)
	around.running = true
	stop := func(status connector.RecordStatus, code string, running bool) {
		t.Helper()
		answer := c.Drain(ctx)
		if answer.Status != status || answer.Code != code || around.running != running {
			t.Fatal(answer.Status, answer.Code, around.running)
		}
	}
	// Without the holds, and over a pending original stop, nothing is sent.
	stop(connector.RecordRefused, "AUTHORITY_CHANGE_IN_PROGRESS", true)
	around.hold(t)
	around.pending = true
	stop(connector.RecordRefused, "AUTHORITY_CHANGE_IN_PROGRESS", true)
	around.pending, around.stuck = false, true
	stop(connector.RecordUnknown, "CONNECTOR_STOP_UNCONFIRMED", false)
	around.running, around.stuck = true, false
	stop(connector.RecordDone, "", false)
}

type cancelledWait struct{}

func (cancelledWait) Wait(ctx context.Context, _ time.Duration) error { return ctx.Err() }

// unshipped is an app that carries no tunnel client.
type unshipped struct {
	capabilityport.Admissions
}

func (unshipped) Facts() host.Facts { return host.Facts{} }
