package resume_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	tunneldomain "github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	authorityapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	startapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
)

// memory is the settings file in memory.
type memory struct {
	saved  *document.Object
	broken bool
}

func (m *memory) Load() (*document.Object, error) {
	if m.broken {
		return nil, errors.New("input/output error")
	}
	return m.saved, nil
}

func (m *memory) Save(next *document.Object, fence repo.DocumentFence) (bool, error) {
	for _, check := range []func() error{fence.BeforeWrite, fence.BeforePublication} {
		if check != nil {
			if err := check(); err != nil {
				return false, err
			}
		}
	}
	m.saved = next
	return true, nil
}

func (m *memory) SaveConditional(_, _ *document.Object, _ repo.DocumentFence) repo.DocumentWrite {
	return repo.DocumentWrite{Publication: settings.DocumentNotWritten}
}

func (m *memory) Fence()      {}
func (m *memory) Room() error { return nil }

// Approved says no approval was ever held: a first run.
func (m *memory) Approved(context.Context) (bool, error) { return false, nil }

// outside is what stands around the start owner: the lifecycle, the session,
// the tunnel and the desktop, all answering at once unless a test says
// otherwise; and the two real holds it is given.
type outside struct {
	// The receipt calls this case never makes.
	repo.VerificationReceipt
	reservation authorityapp.Reservation
	slot        *admission.Slot

	running, unresolved, stuck, pending, unsafe bool
	binding                                     *wire.Binding
	// sending runs while the tunnel client is started.
	sending func()
}

// hold takes both holds, as the resume's drain does.
func (o *outside) hold(t *testing.T) {
	t.Helper()
	_, reserved := o.reservation.HoldStart(context.Background())
	_, claimed := o.slot.Claim()
	if !reserved || !claimed {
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
func (o *outside) Prepare(context.Context, string, connector.StartRevision) error { return nil }
func (o *outside) HasUnconfirmedStop(context.Context) (bool, error)               { return false, nil }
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
func (o *outside) Open(_ context.Context, request capability.OpenRequest) (capability.Opened, error) {
	o.binding = &wire.Binding{BuildID: strings.Repeat("a", 64), ProfileID: "profile",
		BackendGeneration: "successor", RuntimeID: request.RuntimeID, ConnectorGeneration: "1"}
	return capability.Opened{LaunchFile: "/launch", LaunchSHA256: strings.Repeat("a", 64)}, nil
}
func (o *outside) Binding() (wire.Binding, bool) {
	if o.binding == nil {
		return wire.Binding{}, false
	}
	return *o.binding, true
}
func (o *outside) LimitReached(context.Context) (time.Time, bool) { return time.Time{}, false }
func (o *outside) Last() connector.Session {
	binding, open := o.Binding()
	return connector.Session{Binding: binding, Open: open}
}
func (o *outside) Close(context.Context, capability.CloseOrder) (connector.Closure, error) {
	return connector.Closure{}, nil
}
func (o *outside) Begin(context.Context, capability.ConnectorOperation) func(context.Context, capability.ConnectorEnd) {
	return func(context.Context, capability.ConnectorEnd) {}
}
func (o *outside) Sampled(context.Context, capability.ConnectorSample)      {}
func (o *outside) Sample(context.Context, string) (connector.Verdict, bool) { return "", false }
func (o *outside) Reference(context.Context) (string, bool, error)          { return "file:/key", true, nil }
func (o *outside) Clear(context.Context) error                              { return nil }
func (o *outside) Closed() bool                                             { return false }
func (o *outside) Configuring() bool                                        { return false }
func (o *outside) Fresh() bool                                              { return false }
func (o *outside) Fence() *connector.FenceRecovery {
	return &connector.FenceRecovery{Status: "reconciled"}
}
func (o *outside) Resources(context.Context) (client.TunnelResources, error) {
	return client.TunnelResources{Executable: "/run", Directory: "/code"}, nil
}

type tunnel struct{ o *outside }

func (c tunnel) Probe(_ context.Context, selection tunneldomain.Selection) (*tunneldomain.Probed, error) {
	return &tunneldomain.Probed{Executable: *selection.Expected, Version: "1.2.3"}, nil
}
func (c tunnel) Verify(context.Context, tunneldomain.Executable) error {
	if c.o.unsafe {
		return errors.New("TUNNEL_CLIENT_EXECUTABLE_UNSAFE")
	}
	return nil
}
func (c tunnel) Configure(ctx context.Context, configuration client.TunnelConfiguration) error {
	return errors.Join(configuration.Check(ctx), configuration.Confirm(ctx))
}
func (c tunnel) Doctor(ctx context.Context, doctor client.TunnelDoctor) error {
	return doctor.Check(ctx)
}
func (c tunnel) Start(ctx context.Context, start client.TunnelStart) (*client.TunnelStarted, error) {
	if err := start.Confirm(ctx); err != nil {
		return nil, err
	}
	c.o.running = true
	if c.o.sending != nil {
		c.o.sending()
	}
	return &client.TunnelStarted{Outcome: client.TunnelReady, RuntimeGeneration: strings.Repeat("f", 64)}, nil
}
func (c tunnel) Stop() error  { c.o.running = false; return nil }
func (c tunnel) Closing(bool) {}
func (c tunnel) State() tunneldomain.State {
	return tunneldomain.State{Running: c.o.running, Unresolved: c.o.unresolved}
}

// starts is the real start owner over the real settings owner and a stopped
// connection of the desktop's rows.
func starts(t *testing.T) (startapp.Resumes, *outside, app.Starts) {
	t.Helper()
	records := saved(t, "document stopped", strings.NewReplacer())
	c, around := startsOver(records, authorityapp.New(authorityapp.Dependencies{}), &admission.Slot{})
	return c, around, records
}

// saved is the real settings owner over one of the desktop's rows, rewritten by
// the test.
func saved(t *testing.T, name string, edit *strings.Replacer) app.Starts {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/connector-start-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct{ Cases []struct{ Name, Text string } }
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
	owner := app.New(app.Dependencies{Documents: file, History: file, NewID: func() string { return workspace }})
	if _, err := owner.Initialize(context.Background(), app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	return app.Starts{Settings: owner}
}

// startsOver is the real start owner over the records and the two holds of a
// test.
func startsOver(records app.Starts, holder *authorityapp.Service, slot *admission.Slot) (startapp.Resumes, *outside) {
	around := &outside{reservation: authorityapp.Reservation{Authority: holder}, slot: slot}
	service := startapp.New(startapp.Dependencies{Records: records, Reservation: around.reservation, Slot: around.slot,
		Stops: around, Lifecycle: around, Session: around, Tunnel: tunnel{around}, Samples: around,
		Keys: around, Receipts: around, Desktop: around, Log: around, BuildID: strings.Repeat("a", 64),
		Now:   func() time.Time { return time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC) },
		NewID: func() string { return workspace },
		Wait:  func(ctx context.Context, _ time.Duration) error { return ctx.Err() }})
	return startapp.Resumes{Owner: service}, around
}

func TestTheStartsAnswerAndStateArePassedOn(t *testing.T) {
	c, around, records := starts(t)
	if got := c.State(); got != (capability.ResumeState{}) {
		t.Fatalf("%+v", got)
	}
	var during capability.ResumeState
	around.sending = func() { during = c.State() }
	answer := c.Start(context.Background(), false, false)
	if answer.Status != connector.RecordDone || answer.Code != "" {
		t.Fatal(answer.Status, answer.Code)
	}
	if during != (capability.ResumeState{Running: true, Starting: true}) || c.State() != (capability.ResumeState{Running: true}) {
		t.Fatalf("%+v %+v", during, c.State())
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
	if _, ok := around.slot.Claim(); !ok {
		t.Fatal("the slot was taken")
	}
	answer := c.Start(context.Background(), false, false)
	if answer.Status != connector.RecordRefused || answer.Code != "CONNECTOR_ALREADY_RUNNING" || around.running {
		t.Fatal(answer.Status, answer.Code)
	}
}

func TestRepairAndResumeReachTheStartAsAsked(t *testing.T) {
	ctx := context.Background()
	// Only a repair starts over a running connector.
	c, around, _ := starts(t)
	around.running = true
	if answer := c.Start(ctx, false, false); answer.Status != connector.RecordRefused {
		t.Fatal(answer.Status, answer.Code)
	}
	if answer := c.Start(ctx, true, false); answer.Status != connector.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
	// Only an automatic start saves why a refused client left nothing running,
	// and after that record it is not told as a refusal.
	for resume, status := range map[bool]connector.RecordStatus{false: connector.RecordRefused, true: connector.RecordUnknown} {
		c, around, records := starts(t)
		around.unsafe = true
		before := records.Current(ctx).Count("revision")
		answer := c.Start(ctx, false, resume)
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
	answer := c.Start(ctx, false, false)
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
		answer := c.Stop(ctx)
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
