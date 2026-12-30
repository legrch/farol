package process

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// selfTestSlot is a slot whose execution can be replaced.
type selfTestSlot struct {
	capability.Slot
	execution wire.Execution
}

func (s *selfTestSlot) Commands() authority.Commands { return authority.WorkspaceCommands }
func (s *selfTestSlot) Execution() wire.Execution    { return s.execution }

func shellCode(t *testing.T, err error) mutation.SelfTestShellFailure {
	t.Helper()
	var f *mutation.SelfTestShellFailure
	if !errors.As(err, &f) || f == nil {
		t.Fatal("unclassified", err)
	}
	return *f
}

func TestSelfTestSelectsNothingWithoutAShell(t *testing.T) {
	for name, s := range map[string]SelfTest{
		"zero":      {Slot: &selfTestSlot{}},
		"no launch": {Slot: &selfTestSlot{}, Launch: func() capability.ShellSelection { return nil }},
	} {
		if process, ok := s.Select(client.SelfTestCommand{}); process != nil || ok {
			t.Fatal(name, process)
		}
	}
}

// The process keeps the execution it was selected under, and confirms it before
// a read or a cancellation reaches the connector.
func TestSelfTestConfirmsItsSelectedExecutionFirst(t *testing.T) {
	selected := wire.Execution{TaskEpoch: "7"}
	slot := &selfTestSlot{execution: selected}
	var confirmed []wire.Execution
	var refusal error
	reached := 0
	process, ok := SelfTest{Slot: slot, Connector: func() *Connector { reached++; return nil },
		Launch: func() capability.ShellSelection {
			return func(context.Context, capability.Execution, process.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
				return nil, nil, nil
			}
		},
		Confirm: func(_ context.Context, e wire.Execution) error {
			confirmed = append(confirmed, e)
			return refusal
		}}.Select(client.SelfTestCommand{OperationID: "op", CallID: "call", CancelOperationID: "cancel", Input: process.ShellInput{WorkspaceID: "work", RelativeCwd: "."}})
	if !ok || len(confirmed) != 0 || reached != 0 {
		t.Fatal("selection", ok, confirmed, reached)
	}
	slot.execution = wire.Execution{TaskEpoch: "8"}
	calls := []func() error{
		func() error { _, err := process.Read(context.Background(), "handle"); return err },
		func() error { _, err := process.Cancel(context.Background(), "handle"); return err },
	}
	refusal = authority.Fail("CONNECTOR_STALE", "connector")
	for i, call := range calls {
		if got := shellCode(t, call()); got != (mutation.SelfTestShellFailure{Code: "CONNECTOR_STALE", Refused: true}) || reached != 0 || len(confirmed) != i+1 {
			t.Fatal("refused confirmation", i, got, reached)
		}
	}
	refusal = nil
	for i, call := range calls {
		if got := shellCode(t, call()); got != (mutation.SelfTestShellFailure{Code: "PROCESS_INPUT_INVALID", Refused: true}) || reached != i+1 {
			t.Fatal("confirmed call", i, got, reached)
		}
	}
	// A start confirms the same execution inside the connector's own shell.
	refusal = authority.Fail("CONNECTOR_STALE", "connector")
	if _, err := process.Start(context.Background(), nil); shellCode(t, err).Code != "CONNECTOR_STALE" || reached != 3 || len(confirmed) != 5 {
		t.Fatal("start", err, reached, confirmed)
	}
	for _, e := range confirmed {
		if e != selected {
			t.Fatal("confirmed another execution", confirmed)
		}
	}
	// A start inside a run admits only the run's own workspace.
	before := len(confirmed)
	if _, err := process.Start(context.Background(), &capability.SelfTestRun{Workspace: "other"}); shellCode(t, err) != (mutation.SelfTestShellFailure{Code: "PROCESS_INPUT_INVALID", Refused: true}) || len(confirmed) != before {
		t.Fatal("started in another run's workspace", err)
	}
}

func TestSelfTestFailureClassifiesAsTheProcessOutcome(t *testing.T) {
	for _, c := range []struct {
		err  error
		want mutation.SelfTestShellFailure
	}{
		{&process.Failure{Code: "PROCESS_UNAVAILABLE"}, mutation.SelfTestShellFailure{Code: "PROCESS_UNAVAILABLE", Refused: true}},
		{&process.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true}, mutation.SelfTestShellFailure{Code: "PROCESS_OUTCOME_UNKNOWN"}},
		{&process.Failure{Code: "X"}, mutation.SelfTestShellFailure{Code: "X", Refused: true}},
		{authority.Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant"), mutation.SelfTestShellFailure{Code: "AUTHORITY_CAPABILITY_DENIED", Refused: true}},
		{errors.Join(authority.Fail("A", "s"), &process.Failure{Code: "P", Unknown: true}), mutation.SelfTestShellFailure{Code: "P"}},
		{errors.New("lost"), mutation.SelfTestShellFailure{Code: "PROCESS_OUTCOME_UNKNOWN"}},
	} {
		if got := shellCode(t, shellFailure(c.err)); got != c.want {
			t.Fatal(c.err, got)
		}
	}
}

func TestSelfTestReadKeepsTheProcessFacts(t *testing.T) {
	if shellRead(nil) != nil {
		t.Fatal("a read without a window")
	}
	code := 0
	read := shellRead(&OutputResult{State: process.Exited, Observation: Observation{Handle: "handle", Root: process.RootExited, Supervisor: process.SupervisorExited, Waited: true, ExitCode: &code,
		GroupCleanup: process.CleanupConfirmed, DescendantCleanup: process.CleanupConfirmed, Stdout: []byte("x"), StdoutNext: 1, StdoutBytes: 1, OutputDrained: true}})
	if read.Handle != "handle" || read.State != "exited" || read.RootState != "exited" || read.Supervisor != "exited" || read.GroupCleanup != "confirmed" || read.DescendantCleanup != "confirmed" ||
		!read.RootWaited || read.ExitCode == &code || *read.ExitCode != 0 || read.StdoutBase64 != "eA==" || read.StderrBase64 != "" || read.StdoutNext != 1 || read.StdoutBytes != 1 || !read.OutputDrained {
		t.Fatalf("%+v", read)
	}
}
