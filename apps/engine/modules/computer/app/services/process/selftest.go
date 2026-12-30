package process

import (
	"context"
	"encoding/base64"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// SelfTest is the owner of the commands as the self-test asks it for the
// process of one shell check on one connector slot.
type SelfTest struct {
	// Connector is read at each call.
	Connector func() *Connector
	Slot      capability.Slot
	// Launch is the trusted shell selection, nil when none was composed.
	Launch func() capability.ShellSelection
	// Confirm confirms execution is still the slot's live one.
	Confirm func(context.Context, wire.Execution) error
}

var _ capability.SelfTestCommands = SelfTest{}

// Select keeps the execution and the shell selection of this moment: a later
// call confirms that very execution, never the slot's next one.
func (s SelfTest) Select(command client.SelfTestCommand) (capability.SelfTestProcess, bool) {
	if s.Launch == nil {
		return nil, false
	}
	launch := s.Launch()
	if launch == nil {
		return nil, false
	}
	return selected{SelfTest: s, command: command, execution: s.Slot.Execution(), launch: launch}, true
}

// selected is the process of one shell check over the already admitted
// connector slot it was selected on and the execution it had then.
type selected struct {
	SelfTest
	command   client.SelfTestCommand
	execution wire.Execution
	launch    capability.ShellSelection
}

func (s selected) confirm(ctx context.Context) error { return s.Confirm(ctx, s.execution) }

// Start starts the process, for run when it is set.
func (s selected) Start(ctx context.Context, run *capability.SelfTestRun) (*selftest.ShellStarted, error) {
	var owned *Run
	if run != nil {
		owned = &Run{Workspace: run.Workspace, Owner: run.Owner, Owns: run.Owns}
	}
	out, err := For(s.Connector(), s.Slot, s.launch).ForShell(s.confirm, owned).Shell(ctx, ShellCommand{OperationID: s.command.OperationID, CallID: s.command.CallID, Input: s.command.Input,
		Full: s.Slot.Commands() == authority.FullCommands})
	if err != nil {
		return nil, shellFailure(err)
	}
	return &selftest.ShellStarted{Handle: out.Dispatched().Handle}, nil
}

// Read reads the started process from offset zero of each stream, under the
// slot's live execution.
func (s selected) Read(ctx context.Context, handle string) (*selftest.ShellRead, error) {
	if err := s.confirm(ctx); err != nil {
		return nil, shellFailure(err)
	}
	out, err := For(s.Connector(), s.Slot, s.launch).Read(ctx, ReadQuery{OperationID: s.command.OperationID, Request: OutputCommand{Handle: handle}})
	if err != nil {
		return nil, shellFailure(err)
	}
	return shellRead(out.Window()), nil
}

// Cancel cancels the started process, under the slot's live execution.
func (s selected) Cancel(ctx context.Context, handle string) (*selftest.ShellCancelled, error) {
	if err := s.confirm(ctx); err != nil {
		return nil, shellFailure(err)
	}
	out, err := For(s.Connector(), s.Slot, s.launch).Cancel(ctx, CancelCommand{CancelOperationID: s.command.CancelOperationID, OperationID: s.command.OperationID, Handle: handle})
	if err != nil {
		return nil, shellFailure(err)
	}
	stopped := out.Stopped()
	if stopped == nil {
		return nil, nil
	}
	return &selftest.ShellCancelled{Status: stopped.Status}, nil
}

// shellFailure classifies a process error as the connector process outcome
// does: a Failure keeps its code, refused unless its outcome is unknown; an authority
// refusal keeps its code; anything else is an unknown outcome.
func shellFailure(err error) error {
	var failure *processdomain.Failure
	if errors.As(err, &failure) {
		return &mutation.SelfTestShellFailure{Code: failure.Code, Refused: !failure.Unknown}
	}
	var denied *authority.Failure
	if errors.As(err, &denied) {
		return &mutation.SelfTestShellFailure{Code: denied.Code, Refused: true}
	}
	return &mutation.SelfTestShellFailure{Code: "PROCESS_OUTCOME_UNKNOWN"}
}

func shellRead(out *OutputResult) *selftest.ShellRead {
	if out == nil {
		return nil
	}
	o := out.Observation
	var code *int
	if o.ExitCode != nil {
		exit := *o.ExitCode
		code = &exit
	}
	return &selftest.ShellRead{Handle: o.Handle, State: out.State, RootState: o.Root, Supervisor: o.Supervisor,
		RootWaited: o.Waited, ExitCode: code, ExitSignal: o.ExitSignal, GroupCleanup: o.GroupCleanup, DescendantCleanup: o.DescendantCleanup,
		StdoutBase64: base64.StdEncoding.EncodeToString(o.Stdout), StderrBase64: base64.StdEncoding.EncodeToString(o.Stderr), StdoutOffset: o.StdoutOffset, StderrOffset: o.StderrOffset, StdoutNext: o.StdoutNext, StderrNext: o.StderrNext,
		StdoutBytes: o.StdoutBytes, StderrBytes: o.StderrBytes, OutputLimitReached: o.OutputLimitReached, OutputDrained: o.OutputDrained, CancelRequested: o.CancelRequested,
		TimedOut: o.TimedOut, AuthorityLost: o.AuthorityLost}
}
