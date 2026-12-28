package selftest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// commandsDouble is the owner of the commands: it answers its own one process
// and counts each call of it.
type commandsDouble struct {
	absent                      bool
	selected                    []client.SelfTestCommand
	starts, reads, cancels      int
	runs                        []*capability.SelfTestRun
	startErr, readErr, cancelEr error
	handles                     []string
	// during runs inside each call.
	during func()
}

func (p *commandsDouble) Select(command client.SelfTestCommand) (capability.SelfTestProcess, bool) {
	p.selected = append(p.selected, command)
	return p, !p.absent
}

func (p *commandsDouble) Start(_ context.Context, run *capability.SelfTestRun) (*selftest.ShellStarted, error) {
	p.starts++
	p.inside()
	p.runs = append(p.runs, run)
	if p.startErr != nil {
		return nil, p.startErr
	}
	return &selftest.ShellStarted{Handle: "handle"}, nil
}

func (p *commandsDouble) Read(_ context.Context, handle string) (*selftest.ShellRead, error) {
	p.reads++
	p.inside()
	p.handles = append(p.handles, handle)
	if p.readErr != nil {
		return nil, p.readErr
	}
	return &selftest.ShellRead{Handle: handle, State: process.Exited}, nil
}

func (p *commandsDouble) Cancel(_ context.Context, handle string) (*selftest.ShellCancelled, error) {
	p.cancels++
	p.inside()
	p.handles = append(p.handles, handle)
	if p.cancelEr != nil {
		return nil, p.cancelEr
	}
	return &selftest.ShellCancelled{Status: process.CancelStatusRequested}, nil
}

func (p *commandsDouble) inside() {
	if p.during != nil {
		p.during()
	}
}

func shellConnector(slot *slotFake, p *commandsDouble) Connector {
	return Connector{Boundary: boundary(), Slot: slot, Commands: p}
}

func newShell(t *testing.T, p *commandsDouble, kind ShellKind) *ShellCheck {
	t.Helper()
	check, err := shellConnector(guardedSlot(), p).NewShell("work", "op", "call", "cancel", kind)
	if err != nil || len(p.selected) != 1 || p.starts != 0 {
		t.Fatal("selection", err, p.selected, p.starts)
	}
	return check
}

func shellCode(t *testing.T, err error) ShellFailure {
	t.Helper()
	var f *ShellFailure
	if !errors.As(err, &f) || f == nil {
		t.Fatal("unclassified", err)
	}
	return *f
}

func TestNewShellRefusesAnIncompleteSelection(t *testing.T) {
	p := &commandsDouble{}
	absent := guardedSlot()
	absent.present = false
	c := shellConnector(guardedSlot(), p)
	for name, test := range map[string]struct {
		connector                                Connector
		workspace, operation, call, cancellation string
		kind                                     ShellKind
	}{
		"zero":        {Connector{Boundary: boundary()}, "work", "op", "call", "cancel", ShellQuick},
		"no commands": {Connector{Boundary: boundary(), Slot: guardedSlot()}, "work", "op", "call", "cancel", ShellQuick},
		"absent slot": {shellConnector(absent, p), "work", "op", "call", "cancel", ShellQuick},
		"no launch":   {shellConnector(guardedSlot(), &commandsDouble{absent: true}), "work", "op", "call", "cancel", ShellQuick},
		"workspace":   {c, "", "op", "call", "cancel", ShellQuick},
		"operation":   {c, "work", "", "call", "cancel", ShellQuick},
		"call":        {c, "work", "op", "", "cancel", ShellQuick},
		"cancel":      {c, "work", "op", "call", "", ShellQuick},
		"same":        {c, "work", "op", "call", "op", ShellQuick},
		"kind":        {c, "work", "op", "call", "cancel", 0},
	} {
		check, err := test.connector.NewShell(test.workspace, test.operation, test.call, test.cancellation, test.kind)
		if check != nil || shellCode(t, err) != (ShellFailure{Code: "PROCESS_INPUT_INVALID", Refused: true}) {
			t.Fatal(name, check, err)
		}
	}
	if len(p.selected) != 0 {
		t.Fatal("a refused selection reached the owner of the commands", p.selected)
	}
}

// The check is selected once, with its own command, and without a ledger owner
// it cannot be run: unknown alone, refused inside a run.
func TestShellCheckWithoutALedgerOwnerRunsNothing(t *testing.T) {
	p := &commandsDouble{}
	check := newShell(t, p, ShellCancel)
	if p.selected[0] != (client.SelfTestCommand{OperationID: "op", CallID: "call", CancelOperationID: "cancel", Input: ShellInput(ShellCancel, "work")}) {
		t.Fatal("command", p.selected)
	}
	if out := check.Check(context.Background()); out != (CheckShellResult{Status: "unknown", Operation: "op"}) {
		t.Fatalf("%+v", out)
	}
	if out := check.CheckForRun(context.Background(), nil); out != (CheckShellResult{Status: "fail", Code: "PROCESS_UNAVAILABLE"}) {
		t.Fatalf("%+v", out)
	}
	if p.starts != 0 {
		t.Fatal("started")
	}
}

func TestShellStartsAndCancelsItsOriginalProcessOnce(t *testing.T) {
	p := &commandsDouble{}
	s := newShell(t, p, ShellCancel)
	if _, err := s.Read(context.Background()); shellCode(t, err) != (mutation.SelfTestShellFailure{Code: "PROCESS_UNAVAILABLE", Refused: true}) || p.reads != 0 {
		t.Fatal("read before start")
	}
	if _, err := s.Cancel(context.Background()); shellCode(t, err).Code != "PROCESS_UNAVAILABLE" || p.cancels != 0 {
		t.Fatal("cancel before start")
	}
	copy := *s
	started, err := copy.Start(context.Background())
	if err != nil || started.Handle != "handle" || p.starts != 1 || p.runs[0] != nil {
		t.Fatal("start", started, err)
	}
	if _, err := s.Start(context.Background()); shellCode(t, err) != (mutation.SelfTestShellFailure{Code: "PROCESS_SELF_TEST_ALREADY_ATTEMPTED", Refused: true}) || p.starts != 1 {
		t.Fatal("a copy started again")
	}
	if s.bind(&capability.SelfTestRun{}) {
		t.Fatal("bound after start")
	}
	read, err := s.Read(context.Background())
	if err != nil || read.Handle != "handle" || read.State != "exited" || p.reads != 1 {
		t.Fatal("read", read, err)
	}
	ack, err := s.Cancel(context.Background())
	if err != nil || ack.Status != "requested" || p.cancels != 1 {
		t.Fatal("cancel", ack, err)
	}
	if _, err := copy.Cancel(context.Background()); shellCode(t, err).Code != "PROCESS_UNAVAILABLE" || p.cancels != 1 {
		t.Fatal("a copy cancelled again")
	}
	for _, h := range p.handles {
		if h != "handle" {
			t.Fatal("another handle", p.handles)
		}
	}
	// A check that is not cancellable never cancels.
	q := &commandsDouble{}
	quick := newShell(t, q, ShellQuick)
	if _, err := quick.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := quick.Cancel(context.Background()); shellCode(t, err).Code != "PROCESS_UNAVAILABLE" || q.cancels != 0 {
		t.Fatal("quick check cancelled")
	}
	// A failed confirmation still consumes the one cancellation.
	q = &commandsDouble{cancelEr: &ShellFailure{Code: "CONNECTOR_STALE", Refused: true}}
	cancel := newShell(t, q, ShellCancel)
	if _, err := cancel.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := cancel.Cancel(context.Background()); shellCode(t, err) != (mutation.SelfTestShellFailure{Code: "CONNECTOR_STALE", Refused: true}) {
		t.Fatal("confirm refusal")
	}
	q.cancelEr = nil
	if _, err := cancel.Cancel(context.Background()); shellCode(t, err).Code != "PROCESS_UNAVAILABLE" || q.cancels != 1 {
		t.Fatal("cancel retried after a refused confirmation")
	}
	var zero ShellCheck
	if zero.bind(&capability.SelfTestRun{}) {
		t.Fatal("zero shell bound")
	}
	for _, call := range []func() error{
		func() error { _, err := zero.Start(context.Background()); return err },
		func() error { _, err := zero.Read(context.Background()); return err },
		func() error { _, err := zero.Cancel(context.Background()); return err },
	} {
		if shellCode(t, call()).Code != "PROCESS_UNAVAILABLE" {
			t.Fatal("zero shell")
		}
	}
}

// The owner of the commands takes the ledger, and a check is bound to its run
// under the ledger. Neither may wait for the other's lock.
func TestShellHoldsNoLockOverItsOwner(t *testing.T) {
	p := &commandsDouble{}
	s := newShell(t, p, ShellCancel)
	var bound []bool
	p.during = func() { bound = append(bound, s.bind(&capability.SelfTestRun{})) }
	if _, err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(bound, []bool{false, false, false}) || p.starts != 1 || p.cancels != 1 {
		t.Fatal("a started check was bound", bound, p.starts, p.cancels)
	}
}

func TestShellBindsOnceBeforeStart(t *testing.T) {
	p := &commandsDouble{}
	s := newShell(t, p, ShellQuick)
	run := &capability.SelfTestRun{Workspace: "work"}
	if s.bind(nil) || !s.bind(run) || s.bind(run) || s.bind(nil) {
		t.Fatal("bind is not once")
	}
	started, err := s.Start(context.Background())
	if err != nil || started.Handle != "handle" || p.starts != 1 || p.runs[0] != run {
		t.Fatal("bound start", started, err)
	}
}

// A start whose outcome is unknown is never made a second time.
func TestShellKeepsItsAttemptWhenTheStartIsLost(t *testing.T) {
	p := &commandsDouble{startErr: &ShellFailure{Code: "PROCESS_OUTCOME_UNKNOWN"}}
	s := newShell(t, p, ShellQuick)
	if _, err := s.Start(context.Background()); shellCode(t, err) != (ShellFailure{Code: "PROCESS_OUTCOME_UNKNOWN"}) {
		t.Fatal("start error", err)
	}
	if _, err := s.Start(context.Background()); shellCode(t, err).Code != "PROCESS_SELF_TEST_ALREADY_ATTEMPTED" || p.starts != 1 {
		t.Fatal("started again", err, p.starts)
	}
	if _, err := s.Read(context.Background()); shellCode(t, err).Code != "PROCESS_UNAVAILABLE" || p.reads != 0 {
		t.Fatal("read without a handle", err)
	}
}
