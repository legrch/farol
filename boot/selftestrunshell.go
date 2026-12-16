package boot

import (
	"context"
	"encoding/base64"
	"strings"
	"time"
	"unicode/utf8"

	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
)

// shellCheckResult reports only bounded facts; it does not retain raw output or
// create an execution authority. A timeout after Start is always unknown.
type shellCheckResult struct {
	Status, Code, Operation, Handle, CancelOperation string
	Supervisor                                       processct.SupervisorState
	GroupCleanup, DescendantCleanup                  processct.Cleanup
	RootWaited, OutputDrained                        bool
}

// checkShellForRun reserves a single check inside the original whole-run
// fence. A returned process result is not proof that its journal collector or
// descendants have settled; cleanup independently checks those owners.
func (s *SettingsMutationIngress) checkShellForRun(ctx context.Context, r *selfTestRunLease, check *selfTestShell) shellCheckResult {
	refused := shellCheckResult{Status: "fail", Code: "PROCESS_UNAVAILABLE"}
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

func (s *selfTestShell) check(ctx context.Context) shellCheckResult {
	result := shellCheckResult{Status: "unknown", Operation: s.operation}
	recordTerminal := func(out *processct.ReadResponse) {
		result.Supervisor = out.Supervisor
		result.RootWaited = out.RootWaited
		result.GroupCleanup = out.GroupCleanup
		result.DescendantCleanup = out.DescendantCleanup
		result.OutputDrained = out.OutputDrained
	}
	classify := func(err error) shellCheckResult {
		outcome, _ := connectorProcessOutcome(nil, err)
		if outcome != nil {
			result.Code = outcome.Code
			if outcome.Status == "refused" && result.Handle == "" {
				result.Status = "fail"
			}
		}
		return result
	}
	start, err := s.start(ctx)
	if err != nil {
		return classify(err)
	}
	result.Handle = start.Handle
	if s.kind == selftestsvc.ShellCancel {
		read, err := s.read(ctx, 0, 0)
		if err != nil {
			return classify(err)
		}
		if read == nil || read.Handle != start.Handle || read.State == processct.Unknown {
			result.Code = "PROCESS_OUTCOME_UNKNOWN"
			return result
		}
		if read.State != processct.Running {
			recordTerminal(read)
			if (read.State != processct.Terminal && read.State != processct.Exited) || read.RootState != processct.RootExited || read.Supervisor != processct.SupervisorExited || !read.RootWaited || read.GroupCleanup != processct.CleanupConfirmed {
				result.Code = "PROCESS_OUTCOME_UNKNOWN"
				return result
			}
			result.Status, result.Code = "fail", "SELF_TEST_PROCESS_NOT_RUNNING"
			return result
		}
		result.CancelOperation = s.cancelOperation
		ack, err := s.cancel(ctx)
		if err != nil {
			return classify(err)
		}
		if ack == nil || ack.Status != processct.CancelRequested {
			result.Code = "PROCESS_OUTCOME_UNKNOWN"
			return result
		}
	}
	for {
		out, err := s.read(ctx, 0, 0)
		if err != nil {
			return classify(err)
		}
		if out == nil || out.Handle != start.Handle || out.State == processct.Unknown {
			result.Code = "PROCESS_OUTCOME_UNKNOWN"
			return result
		}
		if out.State != processct.Running {
			recordTerminal(out)
			if (out.State != processct.Terminal && out.State != processct.Exited) || out.RootState != processct.RootExited || out.Supervisor != processct.SupervisorExited || !out.RootWaited || out.GroupCleanup != processct.CleanupConfirmed || !out.OutputDrained || out.OutputLimitReached || out.AuthorityLost || out.TimedOut {
				result.Code = "PROCESS_OUTCOME_UNKNOWN"
				return result
			}
			if s.kind == selftestsvc.ShellQuick || s.kind == selftestsvc.ShellGitVersion {
				output, err := base64.StdEncoding.Strict().DecodeString(out.StdoutBase64)
				validOutput := s.kind == selftestsvc.ShellQuick && string(output) == "farol self-test\n" || s.kind == selftestsvc.ShellGitVersion && validSelfTestGitVersion(output)
				if err != nil || out.StdoutOffset != 0 || out.StdoutNext != uint64(len(output)) || out.StdoutBytes != out.StdoutNext || out.StderrOffset != 0 || out.StderrNext != 0 || out.StderrBytes != 0 || out.StderrBase64 != "" || out.ExitCode == nil || *out.ExitCode != 0 || !validOutput {
					result.Status, result.Code = "fail", "SELF_TEST_OUTPUT_MISMATCH"
					return result
				}
			} else if !out.CancelRequested || out.ExitSignal == 0 {
				result.Status, result.Code = "fail", "SELF_TEST_CANCEL_NOT_CONFIRMED"
				return result
			}
			result.Status = "pass"
			return result
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			result.Code = "PROCESS_OUTCOME_UNKNOWN"
			return result
		case <-timer.C:
		}
	}
}

// Availability only: this does not establish repository or hook behavior.
func validSelfTestGitVersion(output []byte) bool {
	if len(output) > 512 || !utf8.Valid(output) {
		return false
	}
	line := string(output)
	const prefix = "git version "
	if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, "\n") || len(line) <= len(prefix)+1 || line[len(prefix)] < '0' || line[len(prefix)] > '9' {
		return false
	}
	for _, r := range strings.TrimSuffix(line, "\n") {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}
