package connector

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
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
	root, _ := renewalRoot(t, &renewalStore{})
	return Dependencies{Publications: root, Claims: func(string) error { return nil },
		Identify: func() client.ConnectorIdentity { return client.ConnectorIdentity{OwnerID: "owner"} },
		Native:   func() store.Workspace { return nil },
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
		IDs: idsDouble{}, Codec: codecDouble{}, Digests: digestDouble{},
		Verifies: func(*session.Service[*Parts], session.SlotHandle) (map[string]envelope.Method, error) {
			return nil, nil
		}}
}

func TestNewRefusesAnIncompleteComposition(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if c, err := New(ended, connectorDependencies(t)); c != nil || err == nil {
		t.Fatal("ended context", err)
	}
	if c, err := New(nil, connectorDependencies(t)); c != nil || err == nil {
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
		"digests":      func(d *Dependencies) { d.Digests = nil },
		"verifies":     func(d *Dependencies) { d.Verifies = nil },
		"admission":    func(d *Dependencies) { d.Admission = nil },
	} {
		d := connectorDependencies(t)
		remove(&d)
		if c, err := New(context.Background(), d); c != nil || err == nil {
			t.Fatal(name, "accepted", err)
		}
	}
}

func TestConnectorReadsItsRootWhenCalled(t *testing.T) {
	d := connectorDependencies(t)
	writer, shell := Writer{}, capability.ShellSelection(nil)
	d.Writer = func() Writer { return writer }
	d.Shell = func() capability.ShellSelection { return shell }
	c, err := New(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	shell = func(context.Context, capability.Execution, client.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		return nil, nil, nil
	}
	if c.Ledger() != nil || c.Composition() != (client.ConnectorComposition{}) {
		t.Fatal("no owner claimed a ledger", c.Composition())
	}
	records := connectorRecords{}
	writer = Writer{Records: records}
	if c.Ledger() != nil || c.Composition() != (client.ConnectorComposition{Write: true, Shell: true, Foreign: true}) {
		t.Fatal("another root's ledger", c.Ledger(), c.Composition())
	}
	writer.Joined = true
	if c.Ledger() != records || c.Composition() != (client.ConnectorComposition{Write: true, Shell: true}) {
		t.Fatal("own ledger", c.Ledger(), c.Composition())
	}
	generation, present, err := c.ApprovalGeneration(context.Background())
	if generation != 7 || !present || err != nil || c.Identity().OwnerID != "owner" || c.Resumable() {
		t.Fatal("root facts", generation, present, err, c.Identity())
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
	c, err := New(context.Background(), d)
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
