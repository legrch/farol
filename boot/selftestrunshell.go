package boot

import (
	"context"

	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
)

// checkShellForRun reserves a single check inside the original whole-run
// fence. A returned process result is not proof that its journal collector or
// descendants have settled; cleanup independently checks those owners.
func (s *SettingsMutationIngress) checkShellForRun(ctx context.Context, r *selfTestRunLease, check *selfTestShell) selftestsvc.CheckShellResult {
	refused := selftestsvc.CheckShellResult{Status: "fail", Code: "PROCESS_UNAVAILABLE"}
	if s == nil || r == nil || ctx == nil || ctx.Err() != nil || check == nil || check.owner == nil || check.owner.mutations != s || check.workspace != r.Workspace() || check.operation == r.Operation() {
		return refused
	}
	call, err := s.selftest.BeginShell(ctx, selftestsvc.BeginShellCommand{Run: r, Claim: func() bool {
		check.mu.Lock()
		defer check.mu.Unlock()
		if check.attempted || check.run != nil {
			return false
		}
		check.run = r
		return true
	}})
	if err != nil {
		return refused
	}
	defer call.End()
	return check.check(call.Context())
}

// check runs the self-test service's shell check over this one process. A
// connector without its mutation owner, which production never builds, has
// no service to check with: that is unknown, before any effect.
func (s *selfTestShell) check(ctx context.Context) selftestsvc.CheckShellResult {
	if s.owner.mutations == nil {
		return selftestsvc.CheckShellResult{Status: "unknown", Operation: s.operation}
	}
	out, _ := s.owner.mutations.selftest.CheckShell(ctx, selftestsvc.CheckShellCommand{Process: selfTestShellProcess{s}, Kind: s.kind, Operation: s.operation, CancelOperation: s.cancelOperation})
	return *out
}

// selfTestShellProcess is the shell check's process port over the boot
// shell owner, until it moves to infra: process values map one to one, and
// every error arrives classified as the desktop process outcome classifies
// it.
type selfTestShellProcess struct{ s *selfTestShell }

func (p selfTestShellProcess) Start(ctx context.Context) (*selftestsvc.ShellStarted, error) {
	out, err := p.s.start(ctx)
	if err != nil {
		return nil, selfTestShellFailure(err)
	}
	return &selftestsvc.ShellStarted{Handle: out.Handle}, nil
}

func (p selfTestShellProcess) Read(ctx context.Context) (*selftestsvc.ShellRead, error) {
	out, err := p.s.read(ctx, 0, 0)
	if err != nil {
		return nil, selfTestShellFailure(err)
	}
	return selfTestShellRead(out), nil
}

func (p selfTestShellProcess) Cancel(ctx context.Context) (*selftestsvc.ShellCancelled, error) {
	out, err := p.s.cancel(ctx)
	if err != nil {
		return nil, selfTestShellFailure(err)
	}
	return selfTestShellCancel(out), nil
}

func selfTestShellFailure(err error) error {
	outcome, _ := connectorProcessOutcome(nil, err)
	return &selftestsvc.ShellFailure{Code: outcome.Code, Refused: outcome.Status == "refused"}
}

func selfTestShellRead(out *processct.ReadResponse) *selftestsvc.ShellRead {
	if out == nil {
		return nil
	}
	return &selftestsvc.ShellRead{Handle: out.Handle, State: selftestsvc.ProcessState(out.State), RootState: selftestsvc.RootState(out.RootState), Supervisor: selftestsvc.SupervisorState(out.Supervisor),
		RootWaited: out.RootWaited, ExitCode: out.ExitCode, ExitSignal: out.ExitSignal, GroupCleanup: selftestsvc.Cleanup(out.GroupCleanup), DescendantCleanup: selftestsvc.Cleanup(out.DescendantCleanup),
		StdoutBase64: out.StdoutBase64, StderrBase64: out.StderrBase64, StdoutOffset: out.StdoutOffset, StderrOffset: out.StderrOffset, StdoutNext: out.StdoutNext, StderrNext: out.StderrNext,
		StdoutBytes: out.StdoutBytes, StderrBytes: out.StderrBytes, OutputLimitReached: out.OutputLimitReached, OutputDrained: out.OutputDrained, CancelRequested: out.CancelRequested,
		TimedOut: out.TimedOut, AuthorityLost: out.AuthorityLost}
}

func selfTestShellCancel(out *processct.CancelResponse) *selftestsvc.ShellCancelled {
	if out == nil {
		return nil
	}
	return &selftestsvc.ShellCancelled{Status: selftestsvc.CancelStatus(out.Status)}
}
