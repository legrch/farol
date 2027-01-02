package process

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

// The use cases run over the real capability of the commands, one ledger double
// and doubles of everything outside the module.
type connectorHarness struct {
	l        *commandfixture.Ledger[*commandcap.Attempt]
	c        *Service
	d        Deps
	commands *commandcap.Capability
	// owner is what the capability is built of; journal is read at each call.
	owner   commandcap.Deps
	journal repoport.ProcessJournal
	slot    *commandfixture.Slot
	owned   commandfixture.Owned
}

// records is the commands' view of the ledger double.
type records struct {
	l *commandfixture.Ledger[*commandcap.Attempt]
}

func (r records) Processes() (repoport.Ledger[*commandcap.Attempt], error) {
	return r.l, nil
}

func newConnectorHarness(t *testing.T) *connectorHarness {
	t.Helper()
	owned := commandfixture.NewOwned(t, nil, nil, false)
	l := commandfixture.NewLedger[*commandcap.Attempt]()
	h := &connectorHarness{
		l:       l,
		journal: &commandfixture.Journal{},
		owned:   owned,
		slot: &commandfixture.Slot{
			Id:     1,
			Served: commandfixture.Scope().Host,
			Live:   true,
			Lease:  commandfixture.ReadAuthority(owned.Clock, owned.Lease.Execution),
		},
	}
	identity := func() clientport.ConnectorIdentity {
		return clientport.ConnectorIdentity{
			OwnerID:    "owner",
			ComputerID: "computer",
			ProfileID:  "profile",
		}
	}
	slots := make(chan struct{}, 2)
	h.owner = commandcap.Deps{
		Writer:   commandWriterStub(func() commandcap.Writer { return commandcap.WriterOf(records{l}, h.journal) }),
		Identity: identityStub(identity),
		Clock:    testClockPort(func() clock.Clock { return owned.Clock }),
		Timers:   commandfixture.Timers{},
		Filter:   plainAudit{},
		Codec:    commandfixture.Measured{},
		Lifetime: t.Context(),
		Slots:    slots,
	}
	h.d = Deps{
		Engine:   commandfixture.Engine(nil, owned.Clock),
		Observe:  observeStub(func(process.Seal) (clientport.ObservationWorkspace, error) { return nil, errors.New("unused") }),
		Filter:   plainAudit{},
		Identity: identityStub(identity),
		Claim:    consumeStub(func(id string) error { l.Claims = append(l.Claims, id); return l.Claim }),
		Timers:   commandfixture.Timers{},
		Slots:    slots,
	}
	h.compose()
	return h
}

// compose builds the commands and the operations over them again.
func (h *connectorHarness) compose() {
	h.commands = commandcap.New(h.owner)
	h.d.Commands = h.commands
	h.c = New(h.d)
}

// stage inserts a finished record of operation with attempt p.
func (h *connectorHarness) stage(operation string, p *commandcap.Attempt, settled bool) {
	h.l.WithGate(func(repoport.LedgerHeld[*commandcap.Attempt]) {
		h.l.Records[operation] = &commandfixture.Record[*commandcap.Attempt]{
			Attempt: p,
			Settled: settled,
		}
	})
}

// admit admits one pending attempt through the commands. Its claim is not one
// of the claims a test counts.
func (h *connectorHarness) admit(t *testing.T, operation, participant string, full bool) capabilityport.StartingAttempt {
	t.Helper()
	claims := len(h.l.Claims)
	started, err := h.commands.Begin(t.Context(), capabilityport.CommandAttempt{
		OperationID: operation,
		Participant: participant,
		Generation:  4,
		Full:        full,
		Owner:       h.slot,
		End:         func() {},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.l.Claims = h.l.Claims[:claims]
	return started
}

// held is a child whose collector waits for the test's verdict: nil lets it
// wait for the child, an error ends it there.
type held struct {
	capabilityport.Process
	verdict chan error
}

func (c held) Wait(ctx context.Context) error {
	if err := <-c.verdict; err != nil {
		return err
	}
	return c.Process.Wait(ctx)
}

// holding is child with its collector held until the test ends.
func holding(t *testing.T, child capabilityport.Process) held {
	out := held{
		Process: child,
		verdict: make(chan error, 1),
	}
	t.Cleanup(func() {
		select {
		case out.verdict <- errors.New("the test ended"):
		default:
		}
	})
	return out
}

// run takes one command of the harness's slot as far as a start does, through
// the commands' own port: admitted, originated and dispatched once, with its
// collector on child. It answers the attempt and what the run answered.
func (h *connectorHarness) run(t *testing.T, operation string, full bool, child capabilityport.Process, workspace clientport.ObservationWorkspace) (*commandcap.Attempt, error) {
	t.Helper()
	journal := h.journal
	// A journal of the test that cannot reserve is lent one for this run.
	if r, err := journal.ConnectorProcessReservation(commandfixture.Scope()); err != nil || r == nil {
		h.journal = &commandfixture.Journal{Reservation: h.owned.R}
	}
	started := h.admit(t, operation, "participant", full)
	_, err := started.Originate(commandfixture.Scope())
	h.journal = journal
	if err != nil {
		t.Fatal(err)
	}
	_, err = started.Run(t.Context(), capabilityport.RunParams{
		Process:   child,
		Workspace: workspace,
		KeepOpen:  full,
	})
	return h.l.Records[operation].Attempt, err
}

// facts is p as the ledger's rules read it, under the ledger gate.
func (h *connectorHarness) facts(p *commandcap.Attempt) ledger.Process {
	var out ledger.Process
	h.l.WithGate(func(repoport.LedgerHeld[*commandcap.Attempt]) { out = p.Process() })
	return out
}

// spied is the commands as the use cases ask them, keeping what they were
// given: the excerpt of a start and how each input ended.
type spied struct {
	capabilityport.Commands
	begun capabilityport.CommandAttempt
	pipe  ended
}

// ended is the pipe as the ends of its inputs leave it.
type ended struct {
	sent    int
	open    bool
	unknown bool
}

func (s *spied) Begin(ctx context.Context, attempt capabilityport.CommandAttempt) (capabilityport.StartingAttempt, error) {
	s.begun = attempt
	return s.Commands.Begin(ctx, attempt)
}

func (s *spied) Write(write capabilityport.CommandWrite) (capabilityport.CommandInput, error) {
	input, err := s.Commands.Write(write)
	if err != nil {
		return nil, err
	}
	return spiedInput{
		CommandInput: input,
		pipe:         &s.pipe,
	}, nil
}

type spiedInput struct {
	capabilityport.CommandInput
	pipe *ended
}

func (i spiedInput) End(params capabilityport.CommandEndParams) {
	if params.Sent {
		i.pipe.sent++
		i.pipe.unknown, i.pipe.open = !params.Known, params.Known && !params.Closed
	}
	i.CommandInput.End(capabilityport.CommandEndParams{
		Sent:   params.Sent,
		Known:  params.Known,
		Closed: params.Closed,
	})
}

func TestConnectorWithoutALedgerRefusesEveryOperation(t *testing.T) {
	commands := commandcap.New(commandcap.Deps{Writer: commandWriterStub(func() commandcap.Writer { return commandcap.Writer{} })})
	c := New(Deps{
		Commands: commands,
		Filter:   plainAudit{},
		Timers:   commandfixture.Timers{},
		Slots:    make(chan struct{}, 1),
	})
	ctx := context.Background()
	slot := &commandfixture.Slot{
		Live:   true,
		Served: commandfixture.Scope().Host,
	}
	if _, err := For(c, slot, selection(nil, nil, nil)).ForStart(confirmed).StartProcess(ctx, StartProcessCommand{
		OperationID: "op",
		CallID:      "call",
		Input: process.ShellInput{
			WorkspaceID: "code",
			RelativeCwd: ".",
		},
	}); commandfixture.FailureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("start without a ledger")
	}
	if _, err := For(c, slot, nil).ReadProcess(ctx, ReadProcessQuery{OperationID: "op"}); commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" {
		t.Fatal("read without a ledger")
	}
	if _, err := For(c, slot, nil).CancelProcess(ctx, CancelProcessCommand{
		CancelOperationID: "c",
		OperationID:       "op",
		Handle:            "h",
	}); commandfixture.FailureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("cancel without a ledger")
	}
	if err := commands.DrainProcesses(ctx); err != nil {
		t.Fatal("drain without a ledger has nothing to do")
	}
}

// Without its journal a connector refuses as one without a ledger does, and a
// drain still counts the attempts the ledger holds.
func TestConnectorWithoutAJournalRefusesEveryOperation(t *testing.T) {
	h := newConnectorHarness(t)
	ctx := context.Background()
	lease, err := For(h.c, h.slot, nil).lease(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.journal = nil
	c := New(h.d)
	if c.d.Commands.Ready() {
		t.Fatal("ready without a journal")
	}
	handle := "h"
	selected := shellDouble(func(context.Context, capabilityport.Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		return nil, nil, nil
	})
	for name, tc := range map[string]struct {
		call func() error
		code string
	}{
		"start": {func() error {
			_, err := For(c, h.slot, selected).ForStart(confirmed).StartProcess(ctx, named(h, "op"))
			return err
		}, "PROCESS_INPUT_INVALID"},
		"read": {func() error {
			_, err := For(c, h.slot, nil).ReadProcess(ctx, ReadProcessQuery{
				OperationID: "op",
				Handle:      handle,
			})
			return err
		}, "PROCESS_UNAVAILABLE"},
		"cold": {func() error {
			_, err := c.cold(ctx, lease, ReadProcessQuery{
				OperationID: "op",
				Handle:      handle,
			}, nil)
			return err
		}, "PROCESS_INPUT_INVALID"},
		"cancel": {func() error {
			_, err := For(c, h.slot, nil).CancelProcess(ctx, CancelProcessCommand{
				CancelOperationID: "c",
				OperationID:       "op",
				Handle:            "h",
			})
			return err
		}, "PROCESS_INPUT_INVALID"},
	} {
		if f := commandfixture.FailureOf(t, tc.call()); f.Code != tc.code || f.Unknown {
			t.Error(name, f)
		}
	}
	if len(h.l.Claims) != 0 || len(h.l.Records) != 0 {
		t.Fatal("a refused operation was recorded", h.l.Claims)
	}
	h.journal = &commandfixture.Journal{Reservation: h.owned.R}
	if _, err := h.run(t, "op", false, holding(t, h.owned.S), commandfixture.WorkspaceOf(h.owned.Launch.Seal(), h.owned.Lease.Execution)); err != nil {
		t.Fatal(err)
	}
	h.journal = nil
	bounded, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	if err := h.commands.DrainProcesses(bounded); err == nil {
		t.Fatal("a running command was drained", err)
	}
}

type identityStub func() clientport.ConnectorIdentity

func (f identityStub) Identity() clientport.ConnectorIdentity {
	return f()
}

type consumeStub func(id string) error

func (f consumeStub) Consume(id string) error {
	return f(id)
}

type observeStub func(seal process.Seal) (clientport.ObservationWorkspace, error)

func (f observeStub) Observe(seal process.Seal) (clientport.ObservationWorkspace, error) {
	return f(seal)
}

type commandWriterStub func() commandcap.Writer

func (f commandWriterStub) CommandWriter() commandcap.Writer {
	return f()
}

type testClockPort func() clock.Clock

func (f testClockPort) CurrentClock() clock.Clock {
	return f()
}

type testGatePort func() gate.Gate

func (f testGatePort) NewGate() gate.Gate {
	return f()
}

type plainAudit struct{}

func (plainAudit) Mask(value string) (string, error) {
	return value, nil
}

// fixedAudit answers the same text for every command.
type fixedAudit string

func (f fixedAudit) Mask(string) (string, error) {
	return string(f), nil
}
