package computerroot_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	auditcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/audit"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	operationscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	computercapabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	auditrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/audit"
	taskcapabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	holding "github.com/legrch/farol/tests/support/admission"
	"github.com/legrch/farol/tests/support/computerfixture"
)

// connectorInputs are what one composition of a connector is given. The writers
// and the shell are fields a test changes afterwards.
type connectorInputs struct {
	ctx      context.Context
	root     *publicationcap.Capability
	edits    func() writecap.Writer
	commands func() commandcap.Writer
	shell    func() computercapabilityport.ShellSelector
	handoff  func(taskcapabilityport.HandoffSlot) *handoffsvc.Service
	journal  computercapabilityport.ConnectorJournal
	clock    clock.Clock
	timers   clientport.Timers
	start    func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (clientport.ConnectorTransport, error)

	held     *ComputerIngress
	shared   accessrepo.Root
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
	return &connectorInputs{
		ctx:      ctx,
		root:     held.root,
		edits:    held.lateEdits,
		commands: held.lateCommands,
		shell:    held.lateShell,
		handoff:  func(taskcapabilityport.HandoffSlot) *handoffsvc.Service { return nil },
		journal:  &connectorJournalFixture{settingsStoreFixture: store},
		clock:    store.clock,
		timers:   systemclock.System{},
		start: func(_ context.Context, b wire.ComputerConnectorBinding, methods map[string]envelope.Method) (clientport.ConnectorTransport, error) {
			endpoint.value = wire.ComputerConnectorEndpoint{
				Binding:    b,
				SocketPath: "/private/tmp/fixture.sock",
				Token:      connectorFixtureToken,
			}
			endpoint.methods = methods
			return endpoint, nil
		},
		held:     held,
		shared:   held.shared(),
		store:    store,
		publish:  request.Publication,
		endpoint: endpoint,
	}
}

func (in *connectorInputs) parts() *container.ConnectorParts {
	return container.NewConnectorShared(in.ctx, in.shared, in.root, in.held.typed, computerfixture.Writer(in.edits), computerfixture.Commands(in.commands), in.shell, in.handoff,
		BuildID, in.clock, in.timers)
}

func (in *connectorInputs) compose(shared *container.ConnectorParts) (*container.Connector, error) {
	return container.NewConnectorSlot(shared, container.SlotDeps(identity.ChatGPT, in.journal, nil, nil, nil, holding.Restriction(in.store), in.start))
}

func (in *connectorInputs) composed(t *testing.T) *container.Connector {
	t.Helper()
	c, err := in.compose(in.parts())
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
		"clock":         func(in *connectorInputs) { in.clock = nil },
		"timers":        func(in *connectorInputs) { in.timers = nil },
	} {
		in := connectorComposition(t)
		remove(in)
		parts := in.parts()
		log := &carriedLog{}
		parts.Log.Owner = log
		// An ended lifetime is the session's refusal; its missing ports are its
		// own private error.
		if c, err := in.compose(parts); c != nil || err == nil || name == "ended context" && !reflect.DeepEqual(err, workspace.Unavailable()) {
			t.Fatal(name, "accepted", err)
		}
		if parts.Backend().Err() != in.ctx.Err() || log.closed != 0 {
			t.Fatal(name, "constructor released a borrowed owner")
		}
		if err := parts.Close(nil); err != nil || log.closed != 1 {
			t.Fatal(name, "backend cleanup", err, log.closed)
		}
	}
	// A composition with no owner at all is refused too.
	shared := container.NewConnectorShared(context.Background(), accessrepo.Root{}, nil, workspacerpc.Typed{}, nil, nil, nil, nil, "", nil, nil)
	defer shared.Close(nil)
	c, err := container.NewConnectorSlot(shared, container.SlotDeps(identity.ChatGPT, nil, nil, nil, nil, nil, nil))
	if c != nil || err == nil {
		t.Fatal("no owner accepted", err)
	}
}

// connectorRecords is a ledger of which no view can be read.
type connectorRecords struct {
	repoport.ConnectorLedger
}

func (connectorRecords) Mutations() (repoport.Ledger[*writecap.Attempt], error) {
	return nil, errors.New("no view")
}
func (connectorRecords) Processes() (repoport.Ledger[*commandcap.Attempt], error) {
	return nil, errors.New("no view")
}

func connectorShell(context.Context, computercapabilityport.Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
	return nil, nil, nil
}

func TestABackendWithoutSlotsClosesItsLogOnce(t *testing.T) {
	in := connectorComposition(t)
	parts := in.parts()
	log := &carriedLog{}
	parts.Log.Owner = log
	if err := parts.Close(); err != nil || log.closed != 1 || parts.Backend().Err() == nil {
		t.Fatal("a backend without slots did not close", err, log.closed)
	}
}

// A launch without a state directory has no root and no fence to admit to.
func TestAConnectionWithoutALaunchRootIsRefused(t *testing.T) {
	methods, end := container.ConnectorMembers(nil, nil)(map[string]envelope.Method{})
	defer end()
	join, ok := methods["computer.member.join"]
	if !ok {
		t.Fatal("no membership is offered", methods)
	}
	out, err := join.Handle(t.Context(), envelope.Request{
		RequestID: "join",
		Body:      []byte(`{"digest":"` + strings.Repeat("a", 64) + `"}`),
	})
	if err != nil || out == nil || out.Code != domain.ErrLifecycleAbsent.Code() {
		t.Fatal("the connection was not refused", out, err)
	}
}

func TestConnectorReadsItsRootWhenCalled(t *testing.T) {
	in := connectorComposition(t)
	edits, commands, shell := writecap.Writer{}, commandcap.Writer{}, computercapabilityport.ShellSelector(nil)
	in.edits = func() writecap.Writer { return edits }
	in.commands = func() commandcap.Writer { return commands }
	in.shell = func() computercapabilityport.ShellSelector { return shell }
	c := in.composed(t)
	// Edits takes the shell selection function, which reads the root when asked.
	shell = shellDouble(connectorShell)
	if c.Edits().Ledger() != nil || c.Edits().Composition() != (clientport.ConnectorComposition{}) {
		t.Fatal("no owner claimed a ledger", c.Edits().Composition())
	}
	records := connectorRecords{}
	edits, commands = writecap.Writer{Records: records}, commandcap.Writer{Records: records}
	if c.Edits().Ledger() != nil || c.Edits().Composition() != (clientport.ConnectorComposition{
		Write:   true,
		Shell:   true,
		Foreign: true,
	}) {
		t.Fatal("another root's ledger", c.Edits().Ledger(), c.Edits().Composition())
	}
	edits.Joined = true
	if c.Edits().Ledger() != records || c.Edits().Composition() != (clientport.ConnectorComposition{
		Write: true,
		Shell: true,
	}) {
		t.Fatal("own ledger", c.Edits().Ledger(), c.Edits().Composition())
	}
	if c.Edits().Identity().OwnerID != in.held.ownerID {
		t.Fatal("root facts", c.Edits().Identity())
	}
	if c.SettingsCurrent(context.Background(), identity.Publication{}) == nil || c.WithApproval(context.Background(), computercapabilityport.WithApprovalParams{
		Publication: identity.Publication{},
		Inspect:     nil,
	}) == nil {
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

func (l *carriedLog) Close() {
	l.closed++
}
func (l *carriedLog) Stopped(confirmed bool) {
	l.stopped = append(l.stopped, confirmed)
}

func TestConnectorCarriesTheOperationsLog(t *testing.T) {
	c := connectorComposition(t).composed(t)
	// The methods are those boot opens; the test only watches how the log ends.
	pipes, err := auditrpc.Open(operationscap.New(t.Context(), operationscap.Deps{
		Log:    auditcap.New(auditcap.Deps{}),
		Timers: systemclock.System{},
		Gate:   &sync.Mutex{},
	}))
	if err != nil {
		t.Fatal(err)
	}
	log, reference := &carriedLog{}, audit.Reference{
		OperationID: "operation",
		BuildID:     "build",
		RuntimeID:   "runtime",
	}
	pipes.Owner = log
	c.Log = pipes
	if _, offered := c.Methods()["operation.log.flush"]; !offered {
		t.Fatal("not on the host pipe")
	}
	if fact := c.Commands().ProcessEnd(context.Background(), reference); fact != nil {
		t.Fatal("an end nobody observed")
	}
	if err := c.ConnectorParts.Close(c); err != nil || log.closed != 1 {
		t.Fatal("not closed with the connector", err, log.closed)
	}
	if fact := c.Commands().ProcessEnd(context.Background(), reference); fact != nil {
		t.Fatal("read after the lifetime")
	}
}

func TestConnectorTellsTheLogHowTheStopEnded(t *testing.T) {
	log := &carriedLog{}
	(&container.ConnectorParts{}).Stopped(nil)
	c := &container.ConnectorParts{}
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
	c := &container.ConnectorParts{}
	if err := c.Commands().DrainProcesses(context.Background()); err != nil {
		t.Fatal("a composition without a ledger drained", err)
	}
}

func TestConnectorDrainRefusesAnUnreadableLedger(t *testing.T) {
	in := connectorComposition(t)
	commands := commandcap.Writer{}
	in.commands = func() commandcap.Writer { return commands }
	c := in.composed(t)
	if err := c.Commands().DrainProcesses(context.Background()); err != nil {
		t.Fatal("nothing to drain", err)
	}
	commands.Records = connectorRecords{}
	if err := c.Commands().DrainProcesses(context.Background()); err == nil || err.Error() != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN (operation-store)" {
		t.Fatal("an unreadable ledger was reported drained", err)
	}
}

func TestSlotShutdownKeepsCollectionLogAndPublication(t *testing.T) {
	s, store, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{
		connectorProcessJournalDouble: journal,
		s:                             s,
		digest:                        strings.Repeat("a", 64),
	}
	s.mutations().dependencies.Repository = publisher
	shared := s.ConnectorParts
	records := auditrepo.New(filepath.Join(t.TempDir(), "operations"), audit.Kept, time.Now)
	log := operationscap.New(shared.Backend(), operationscap.Deps{
		Log: auditcap.New(auditcap.Deps{
			Repository: records,
			Clock:      systemclock.System{},
			Limits:     audit.Kept,
			Generation: "backend",
			Gate:       &sync.Mutex{},
		}),
		Timers: systemclock.System{},
		Gate:   &sync.Mutex{},
	})
	pipes, err := auditrpc.Open(log)
	if err != nil {
		t.Fatal(err)
	}
	shared.Log = pipes
	defer shared.Close(nil)
	before, err := s.root.root.Acknowledged(t.Context(), store.approval.Generation)
	if err != nil {
		t.Fatal(err)
	}
	start := startConnectorProcessFixture(t, s, child)
	done := processCollectionDone(s, start.OperationID)
	if err := s.Shutdown(); err != nil || s.Lifetime.Err() == nil || connectorSlotUsable(s) {
		t.Fatal("slot did not settle", err)
	}
	if after, err := s.root.root.Acknowledged(t.Context(), store.approval.Generation); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("publication changed", after, err)
	}
	child.terminal = true
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	host := journal.scope.Host
	reference := audit.Reference{
		OperationID: start.OperationID,
		BuildID:     host.BuildID,
		RuntimeID:   host.RuntimeID,
	}
	if fact := shared.Commands().ProcessEnd(t.Context(), reference); fact == nil || publisher.publishes != 1 {
		t.Fatal("the backend lost the original command")
	}
	event := audit.Marshal(audit.Own{
		Source:  "You",
		Kind:    "general.update",
		Outcome: "done",
	}.Event(time.Now()))
	entries, _, err := log.Append(t.Context(), "", []audit.Item{{Event: event}}, nil)
	if err != nil || !slices.Equal(entries, []string{audit.AppendKept}) {
		t.Fatal("log refused a backend event", entries, err)
	}
	if err := shared.Close(nil); err != nil {
		t.Fatal(err)
	}
	if fact := shared.Commands().ProcessEnd(t.Context(), reference); fact != nil {
		t.Fatal("command result outlived the backend")
	}
	if _, _, err := log.Append(t.Context(), "", []audit.Item{{Event: event}}, nil); err == nil {
		t.Fatal("the log accepted another event after backend shutdown")
	}
}

func TestSlotFailureLeavesTheBackendAndItsSessionAlive(t *testing.T) {
	in := connectorComposition(t)
	shared := in.parts()
	owner := &carriedLog{}
	shared.Log.Owner = owner
	good := container.SlotDeps(identity.ChatGPT, in.journal, nil, nil, nil, holding.Restriction(in.store), in.start)
	live, err := container.NewConnectorSlot(shared, good)
	if err != nil {
		t.Fatal(err)
	}
	defer shared.Close(live)
	before, err := in.root.Acknowledged(t.Context(), in.store.approval.Generation)
	if err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]struct {
		id   identity.Client
		stop repoport.OriginalStopValidator
	}{
		"unknown client":        {},
		"foreign original stop": {identity.ClaudeLocal, connectorOriginalStopFixture{}},
	} {
		deps := container.SlotDeps(bad.id, in.journal, nil, nil, bad.stop, nil, in.start)
		if refused, err := container.NewConnectorSlot(shared, deps); err == nil || refused != nil {
			t.Fatal("accepted invalid slot", name)
		}
		if live.Lifetime.Err() != nil || shared.Backend().Err() != nil || owner.closed != 0 {
			t.Fatal("failed slot ended another owner", name)
		}
		if after, err := in.root.Acknowledged(t.Context(), in.store.approval.Generation); err != nil || !reflect.DeepEqual(before, after) {
			t.Fatal("failed slot changed the publication", after, err)
		}
	}
}

func TestBackendClosesTheLogOnceAfterTheSlot(t *testing.T) {
	s, journal, _, endpoint, input := newConnectorFixture(t)
	endpoint.open(t, s, "open-before-shutdown", input)
	log := &carriedLog{}
	s.Log.Owner = log
	endpoint.afterClose = func() {
		if log.closed != 0 || s.Lifetime.Err() == nil {
			t.Error("the log closed before the session settled")
		}
	}
	for range 2 {
		if err := s.ConnectorParts.Close(s.Connector); err != nil {
			t.Fatal(err)
		}
	}
	if endpoint.closes != 1 || journal.withdrawals != 1 || log.closed != 1 || s.Backend().Err() == nil {
		t.Fatal(endpoint.closes, journal.withdrawals, log.closed)
	}
}
