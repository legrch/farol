package computerroot_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/boot/container"
	auditcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

// connectorInputs are what one composition of a connector is given. The writers
// and the shell are fields a test changes afterwards.
type connectorInputs struct {
	ctx      context.Context
	root     *publication.Service
	edits    func() mutationsvc.Writer
	commands func() processsvc.Writer
	shell    func() computercapability.ShellSelection
	codex    func() *selection.HostRead
	handoff  func() *handoffsvc.Run
	journal  computerrepo.ConnectorJournal
	clock    port.Clock
	start    func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error)

	held     *ComputerIngress
	shared   rootinfra.Root
	store    *settingsStoreFixture
	publish  wire.ComputerAuthorityPublication
	endpoint *connectorEndpointFixture
}

// connectorComposition is a complete composition over a root of its own, without
// a mutation owner and without a shell.
func connectorComposition(t *testing.T) *connectorInputs {
	t.Helper()
	held, store, _, request := settingsFixture(t)
	store.PutApproval(store.approval)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	endpoint := &connectorEndpointFixture{t: t}
	return &connectorInputs{ctx: ctx, root: held.root, edits: held.lateEdits, commands: held.lateCommands, shell: held.lateShell,
		codex: func() *selection.HostRead { return nil }, handoff: func() *handoffsvc.Run { return nil },
		journal: &connectorJournalFixture{settingsStoreFixture: store}, clock: store.clock,
		start: func(_ context.Context, b wire.ComputerConnectorBinding, methods map[string]envelope.Method) (computerclient.ConnectorTransport, error) {
			endpoint.value = wire.ComputerConnectorEndpoint{Binding: b, SocketPath: "/private/tmp/fixture.sock", Token: connectorFixtureToken}
			endpoint.methods = methods
			return endpoint, nil
		},
		held: held, shared: held.shared(), store: store, publish: request.Publication, endpoint: endpoint}
}

func (in *connectorInputs) compose() (*container.Connector, error) {
	return container.ComputerConnector(in.ctx, in.shared, in.root, in.held.typed, in.edits, in.commands, in.shell, in.codex, in.handoff,
		BuildID, in.journal, in.clock, in.start, nil, nil)
}

func (in *connectorInputs) composed(t *testing.T) *container.Connector {
	t.Helper()
	c, err := in.compose()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestConnectorCompositionRefusesAnIncompleteOne(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for name, remove := range map[string]func(*connectorInputs){
		"ended context": func(in *connectorInputs) { in.ctx = ended },
		"nil context":   func(in *connectorInputs) { in.ctx = nil },
		"claims":        func(in *connectorInputs) { in.shared.Claim = nil },
		"native":        func(in *connectorInputs) { in.shared.Native = nil },
		"publications":  func(in *connectorInputs) { in.root = nil },
		"edits":         func(in *connectorInputs) { in.edits = nil },
		"commands":      func(in *connectorInputs) { in.commands = nil },
		"shell":         func(in *connectorInputs) { in.shell = nil },
		"codex":         func(in *connectorInputs) { in.codex = nil },
		"handoff":       func(in *connectorInputs) { in.handoff = nil },
		"journal":       func(in *connectorInputs) { in.journal = nil },
		"clock":         func(in *connectorInputs) { in.clock = nil },
		"dial":          func(in *connectorInputs) { in.start = nil },
	} {
		in := connectorComposition(t)
		remove(in)
		if c, err := in.compose(); c != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Fatal(name, "accepted", err)
		}
	}
	// A composition with no owner at all gets the same refusal.
	c, err := container.ComputerConnector(context.Background(), rootinfra.Root{}, nil, workspacerpc.Typed{}, nil, nil, nil, nil, nil, "", nil, nil, nil, nil, nil)
	if c != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
		t.Fatal("no owner accepted", err)
	}
}

// connectorRecords is a ledger of which no view can be read.
type connectorRecords struct{ computerrepo.ConnectorLedger }

func (connectorRecords) Mutations() (computerrepo.Ledger[*mutationsvc.Attempt], error) {
	return nil, errors.New("no view")
}
func (connectorRecords) Processes() (computerrepo.Ledger[*processsvc.Attempt], error) {
	return nil, errors.New("no view")
}

func connectorShell(context.Context, computercapability.Execution, processdomain.ShellInput) (computerclient.Prepared, computerclient.ObservationWorkspace, error) {
	return nil, nil, nil
}

func TestConnectorReadsItsRootWhenCalled(t *testing.T) {
	in := connectorComposition(t)
	edits, commands, shell := mutationsvc.Writer{}, processsvc.Writer{}, computercapability.ShellSelection(nil)
	in.edits = func() mutationsvc.Writer { return edits }
	in.commands = func() processsvc.Writer { return commands }
	in.shell = func() computercapability.ShellSelection { return shell }
	c := in.composed(t)
	// Edits takes the shell selection function, which reads the root when asked.
	shell = connectorShell
	if c.Edits().Ledger() != nil || c.Edits().Composition() != (computerclient.ConnectorComposition{}) {
		t.Fatal("no owner claimed a ledger", c.Edits().Composition())
	}
	records := connectorRecords{}
	edits, commands = mutationsvc.Writer{Records: records}, processsvc.Writer{Records: records}
	if c.Edits().Ledger() != nil || c.Edits().Composition() != (computerclient.ConnectorComposition{Write: true, Shell: true, Foreign: true}) {
		t.Fatal("another root's ledger", c.Edits().Ledger(), c.Edits().Composition())
	}
	edits.Joined = true
	if c.Edits().Ledger() != records || c.Edits().Composition() != (computerclient.ConnectorComposition{Write: true, Shell: true}) {
		t.Fatal("own ledger", c.Edits().Ledger(), c.Edits().Composition())
	}
	if c.Edits().Identity().OwnerID != in.held.ownerID {
		t.Fatal("root facts", c.Edits().Identity())
	}
	if c.SettingsCurrent(context.Background(), connectorwire.Publication{}) == nil || c.WithApproval(context.Background(), connectorwire.Publication{}, nil) == nil {
		t.Fatal("a publication without authority was accepted")
	}
	if got := c.Methods(); len(got) != 0 {
		t.Fatal("host methods without an operations log", got)
	}
	if c.Service == nil {
		t.Fatal("a composed connector has no session")
	}
}

func TestConnectorShutdownEndsTheLifetime(t *testing.T) {
	// A connector that was not composed has no session and no log to end.
	if err := (&container.Connector{}).Shutdown(); err != nil {
		t.Fatal(err)
	}
	c := connectorComposition(t).composed(t)
	if err := c.Shutdown(); err != nil || c.Lifetime.Err() == nil {
		t.Fatal("shutdown", err)
	}
}

type carriedLog struct {
	closed  int
	stopped []bool
}

func (l *carriedLog) Close()                 { l.closed++ }
func (l *carriedLog) Stopped(confirmed bool) { l.stopped = append(l.stopped, confirmed) }

func TestConnectorCarriesTheOperationsLog(t *testing.T) {
	c := connectorComposition(t).composed(t)
	// The methods are those boot opens; the test only watches how the log ends.
	pipes, err := bind.OperationsLog(operations.New(t.Context(), operations.Dependencies{Log: auditcap.New(auditcap.Dependencies{}), Timers: systemclock.System{}, Gate: &sync.Mutex{}}))
	if err != nil {
		t.Fatal(err)
	}
	log, reference := &carriedLog{}, audit.Reference{OperationID: "operation", BuildID: "build", RuntimeID: "runtime"}
	pipes.Owner = log
	c.Log = pipes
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

func TestConnectorTellsTheLogHowTheStopEnded(t *testing.T) {
	log := &carriedLog{}
	(&container.Connector{}).Stopped(nil)
	c := &container.Connector{}
	c.Log.Owner = log
	c.Stopped(nil)
	c.Stopped(errors.New("one owner did not confirm"))
	if !slices.Equal(log.stopped, []bool{true, false}) {
		t.Fatal(log.stopped)
	}
}

// Without a writer of the commands there is nothing to drain and every command
// has ended.
func TestAZeroConnectorHasNoCommands(t *testing.T) {
	c := &container.Connector{}
	if err := c.Commands().DrainProcesses(context.Background()); err != nil {
		t.Fatal("a composition without a ledger drained", err)
	}
}

func TestConnectorDrainRefusesAnUnreadableLedger(t *testing.T) {
	in := connectorComposition(t)
	commands := processsvc.Writer{}
	in.commands = func() processsvc.Writer { return commands }
	c := in.composed(t)
	if err := c.Commands().DrainProcesses(context.Background()); err != nil {
		t.Fatal("nothing to drain", err)
	}
	commands.Records = connectorRecords{}
	var failure *mutationct.Failure
	if err := c.Commands().DrainProcesses(context.Background()); !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || failure.Source != "operation-store" || failure.Retry != "never" {
		t.Fatal("an unreadable ledger was reported drained", err)
	}
}
