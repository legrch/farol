package boot

import (
	"context"

	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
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
		return check.process.Bind(check.start(&processsvc.Run{Workspace: r.Workspace(), Owner: r.Owner(), Owns: func() bool {
			out, _ := s.selftest.Owns(context.Background(), selftestsvc.OwnsQuery{Run: r})
			return out.Owns
		}}))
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
	out, _ := s.owner.mutations.selftest.CheckShell(ctx, selftestsvc.CheckShellCommand{Process: s.process, Kind: s.kind, Operation: s.operation, CancelOperation: s.cancelOperation})
	return *out
}
