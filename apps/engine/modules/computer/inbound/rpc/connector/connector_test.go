package connector

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

type connectorAdmission struct{ client.Admission }
type connectorJournalStub struct{ repo.ConnectorJournal }
type connectorClockStub struct{ port.Clock }

type connectorRecords struct{ repo.ConnectorLedger }

func (connectorRecords) Mutations() (repo.Ledger[*mutationsvc.Attempt], error) {
	return nil, errors.New("no view")
}
func (connectorRecords) Processes() (repo.Ledger[*processsvc.Attempt], error) {
	return nil, errors.New("no view")
}

// connectorDependencies is a composition whose ports are never called.
func connectorDependencies(t *testing.T) Dependencies {
	t.Helper()
	return Dependencies{Publications: connectorRoot(t), Claims: func(string) error { return nil },
		Identify: func() client.ConnectorIdentity { return client.ConnectorIdentity{OwnerID: "owner"} },
		Native:   func() store.Files { return nil },
		Status:   func(context.Context) (uint64, bool, error) { return 7, true, nil },
		Authority: func(context.Context, domain.Publication) (capability.CurrentOwnerApproval, error) {
			return nil, errors.New("foreign publication")
		},
		Writer: func() Writer { return Writer{} }, Shell: func() capability.ShellSelection { return nil },
		Journal: connectorJournalStub{}, Clock: connectorClockStub{}, Admission: connectorAdmission{},
		Dial:    routeDial,
		Observe: func(processsvc.Seal) (processsvc.ObservationWorkspace, error) { return nil, errors.New("no workspace") },
		Bound: func(b domain.Binding) wire.ComputerConnectorBinding {
			return wire.ComputerConnectorBinding{RuntimeId: b.RuntimeID, ConnectorGeneration: b.ConnectorGeneration}
		},
		IDs: idsDouble{}, Codec: codecDouble{}, AuditCodec: auditCodecDouble{}, Digests: digestDouble{},
		Workspace: func(*execution.Route, wire.Context) (map[string]envelope.Method, func(context.Context, workspacect.ReadRequest) string) {
			return map[string]envelope.Method{}, nil
		},
		Verifies: func(*session.Service[*Parts], session.SlotHandle) (map[string]envelope.Method, error) {
			return nil, nil
		}}
}

func TestComposeRefusesAnIncompleteComposition(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if c, err := Compose(ended, connectorDependencies(t)); c != nil || err == nil {
		t.Fatal("ended context", err)
	}
	if c, err := Compose(nil, connectorDependencies(t)); c != nil || err == nil {
		t.Fatal("nil context", err)
	}
	for name, remove := range map[string]func(*Dependencies){
		"publications": func(d *Dependencies) { d.Publications = nil },
		"claims":       func(d *Dependencies) { d.Claims = nil },
		"identity":     func(d *Dependencies) { d.Identify = nil },
		"native":       func(d *Dependencies) { d.Native = nil },
		"status":       func(d *Dependencies) { d.Status = nil },
		"authority":    func(d *Dependencies) { d.Authority = nil },
		"writer":       func(d *Dependencies) { d.Writer = nil },
		"shell":        func(d *Dependencies) { d.Shell = nil },
		"journal":      func(d *Dependencies) { d.Journal = nil },
		"clock":        func(d *Dependencies) { d.Clock = nil },
		"dial":         func(d *Dependencies) { d.Dial = nil },
		"observe":      func(d *Dependencies) { d.Observe = nil },
		"binding":      func(d *Dependencies) { d.Bound = nil },
		"ids":          func(d *Dependencies) { d.IDs = nil },
		"codec":        func(d *Dependencies) { d.Codec = nil },
		"audit codec":  func(d *Dependencies) { d.AuditCodec = nil },
		"digests":      func(d *Dependencies) { d.Digests = nil },
		"verifies":     func(d *Dependencies) { d.Verifies = nil },
		"workspace":    func(d *Dependencies) { d.Workspace = nil },
		"admission":    func(d *Dependencies) { d.Admission = nil },
	} {
		d := connectorDependencies(t)
		remove(&d)
		if c, err := Compose(context.Background(), d); c != nil || err == nil {
			t.Fatal(name, "accepted", err)
		}
	}
}

func TestConnectorReadsItsRootWhenCalled(t *testing.T) {
	d := connectorDependencies(t)
	writer, shell := Writer{}, capability.ShellSelection(nil)
	d.Writer = func() Writer { return writer }
	d.Shell = func() capability.ShellSelection { return shell }
	c, err := Compose(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	shell = func(context.Context, capability.Execution, process.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		return nil, nil, nil
	}
	if c.Edits().Ledger() != nil || c.Edits().Composition() != (client.ConnectorComposition{}) {
		t.Fatal("no owner claimed a ledger", c.Edits().Composition())
	}
	records := connectorRecords{}
	writer = Writer{Edits: mutationsvc.Writer{Records: records}, Commands: processsvc.Writer{Records: records}}
	if c.Edits().Ledger() != nil || c.Edits().Composition() != (client.ConnectorComposition{Write: true, Shell: true, Foreign: true}) {
		t.Fatal("another root's ledger", c.Edits().Ledger(), c.Edits().Composition())
	}
	writer.Edits.Joined = true
	if c.Edits().Ledger() != records || c.Edits().Composition() != (client.ConnectorComposition{Write: true, Shell: true}) {
		t.Fatal("own ledger", c.Edits().Ledger(), c.Edits().Composition())
	}
	generation, present, err := c.ApprovalGeneration(context.Background())
	if generation != 7 || !present || err != nil || c.Edits().Identity().OwnerID != "owner" {
		t.Fatal("root facts", generation, present, err, c.Edits().Identity())
	}
	if c.SettingsCurrent(context.Background(), domain.Publication{}) == nil || c.WithApproval(context.Background(), domain.Publication{}, nil) == nil {
		t.Fatal("a publication without authority was accepted")
	}
	if got := c.Methods(); len(got) != 0 {
		t.Fatal("host methods without an operations log", got)
	}
	if missing := (*Connector)(nil); c.Sessions() != c.Service || missing.Sessions() != nil {
		t.Fatal("the session is not the connector's")
	}
}

func TestShutdownEndsTheLifetime(t *testing.T) {
	var missing *Connector
	if err := missing.Shutdown(); err != nil {
		t.Fatal(err)
	}
	d := connectorDependencies(t)
	d.Admission = &connectorOpenAdmission{}
	c, err := Compose(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Shutdown(); err != nil || c.Lifetime.Err() == nil {
		t.Fatal("shutdown", err)
	}
}

// connectorOpenAdmission admits every caller of a connector without a slot.
type connectorOpenAdmission struct{}

func (*connectorOpenAdmission) Enter(ctx context.Context) error { return ctx.Err() }
func (*connectorOpenAdmission) Leave()                          {}

// digestDouble stands for the digests; nothing here takes one.
type digestDouble struct{ capability.ConnectorDigester }

// idsDouble and codecDouble stand for the host edge; nothing here opens.
type idsDouble struct{ client.IDs }
type codecDouble struct{ client.ConnectorCodec }
type auditCodecDouble struct{ client.AuditCodec }

type carriedLog struct {
	closed  int
	stopped []bool
}

func (*carriedLog) Host() map[string]envelope.Method {
	return map[string]envelope.Method{"operation.log.flush": {}}
}
func (*carriedLog) Socket(func(context.Context, workspacect.ReadRequest) string) map[string]envelope.Method {
	return nil
}
func (l *carriedLog) Close()                 { l.closed++ }
func (l *carriedLog) Stopped(confirmed bool) { l.stopped = append(l.stopped, confirmed) }

func TestTheConnectorCarriesTheOperationsLog(t *testing.T) {
	d := connectorDependencies(t)
	d.Admission = &connectorOpenAdmission{}
	c, err := Compose(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	log, reference := &carriedLog{}, audit.Reference{OperationID: "operation", BuildID: "build", RuntimeID: "runtime"}
	c.Log = log
	if _, offered := c.Methods()["operation.log.flush"]; !offered {
		t.Fatal("not on the host pipe")
	}
	if _, observed := c.Commands().ProcessEnd(context.Background(), reference); observed {
		t.Fatal("an end nobody observed")
	}
	if err := c.Shutdown(); err != nil || log.closed != 1 {
		t.Fatal("not closed with the connector", err, log.closed)
	}
	if _, observed := c.Commands().ProcessEnd(context.Background(), reference); observed {
		t.Fatal("read after the lifetime")
	}
}

func TestTheConnectorTellsTheLogHowTheStopEnded(t *testing.T) {
	log := &carriedLog{}
	(&Connector{}).Stopped(nil)
	var none *Connector
	none.Stopped(nil)
	c := &Connector{}
	c.Log = log
	c.Stopped(nil)
	c.Stopped(errors.New("one owner did not confirm"))
	if !slices.Equal(log.stopped, []bool{true, false}) {
		t.Fatal(log.stopped)
	}
}

// Without a connector, and without an owner of the writes, there is nothing to
// drain and every command has ended.
func TestAMissingConnectorHasNoCommands(t *testing.T) {
	for _, c := range []*Connector{nil, {}} {
		if err := c.Commands().DrainProcesses(context.Background()); err != nil {
			t.Fatal("a composition without a ledger drained", err)
		}
		if !c.Commands().CommandsEnded(context.Background(), 0) {
			t.Fatal("a composition without a ledger runs a command")
		}
	}
	var retired *mutationct.Failure
	if !errors.As(processRetirement(), &retired) || retired.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || retired.Source != "operation-store" || retired.Retry != "never" {
		t.Fatal("retirement refusal", processRetirement())
	}
}

func TestDrainRefusesAnUnreadableLedger(t *testing.T) {
	d := connectorDependencies(t)
	writer := Writer{}
	d.Writer = func() Writer { return writer }
	c, err := Compose(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Commands().DrainProcesses(context.Background()); err != nil {
		t.Fatal("nothing to drain", err)
	}
	writer.Commands.Records = connectorRecords{}
	var failure *mutationct.Failure
	if err := c.Commands().DrainProcesses(context.Background()); !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		t.Fatal("an unreadable ledger was reported drained", err)
	}
	if c.Commands().CommandsEnded(context.Background(), 0) {
		t.Fatal("commands nobody can count have ended")
	}
}

// connectorRoot is a publication service nothing here publishes with.
func connectorRoot(t *testing.T) *publication.Service {
	t.Helper()
	s, err := publication.New(publication.Dependencies{Effects: &sync.Mutex{}, Projection: &sync.RWMutex{}, Fence: &sync.Mutex{}, State: &sync.Mutex{},
		Claims: func(publication.Gate, func() bool) (publication.Claims, error) {
			return publication.ClaimFunc(func(string) error { return nil }), nil
		},
		Store: struct{ repo.PublicationStore }{}, Codec: struct{ client.PublicationCodec }{}, Identity: func() authority.PublicationIdentity { return authority.PublicationIdentity{} },
		Clock: func() port.Clock { return connectorClockStub{} }, Timers: systemclock.System{}, NewID: func() (string, error) { return "id", nil },
		Unavailable: func() error { return errors.New("unavailable") }, PublicationUnknown: func() error { return errors.New("unknown") }})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
