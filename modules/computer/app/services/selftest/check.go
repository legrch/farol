package selftest

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// shellPoll paces a shell check's reads of a running process.
const shellPoll = 25 * time.Millisecond

// ProcessState is a shell check process's state.
type ProcessState string

// The process states a shell check reads.
const (
	ProcessRunning  ProcessState = "running"
	ProcessTerminal ProcessState = "terminal"
	ProcessExited   ProcessState = "exited"
	ProcessUnknown  ProcessState = "unknown"
)

// SupervisorState is the state of a process's supervisor.
type SupervisorState string

// The supervisor states a shell check reads.
const (
	SupervisorRunning SupervisorState = "running"
	SupervisorExited  SupervisorState = "exited"
	SupervisorUnknown SupervisorState = "unknown"
)

// RootState is the state of a process's root.
type RootState string

// The root states a shell check reads.
const (
	RootRunning RootState = "running"
	RootExited  RootState = "exited"
)

// Cleanup is the state of a process group's or its descendants' cleanup.
type Cleanup string

// The cleanup states a shell check reads.
const (
	CleanupPending    Cleanup = "pending"
	CleanupConfirmed  Cleanup = "confirmed"
	CleanupUnverified Cleanup = "unverified"
)

// CancelStatus is a cancellation's acknowledgement.
type CancelStatus string

// The cancellation acknowledgements a shell check reads.
const (
	CancelRequested       CancelStatus = "requested"
	CancelAlreadyTerminal CancelStatus = "already_terminal"
	CancelUnknown         CancelStatus = "unknown"
)

// ShellStarted is a started check process's handle.
type ShellStarted struct{ Handle string }

// ShellRead is one read of a check process from offset zero of each stream:
// exactly the facts a shell check classifies.
type ShellRead struct {
	Handle                                                                       string
	State                                                                        ProcessState
	RootState                                                                    RootState
	Supervisor                                                                   SupervisorState
	RootWaited                                                                   bool
	ExitCode                                                                     *int
	ExitSignal                                                                   int
	GroupCleanup, DescendantCleanup                                              Cleanup
	StdoutBase64, StderrBase64                                                   string
	StdoutOffset, StderrOffset, StdoutNext, StderrNext, StdoutBytes, StderrBytes uint64
	OutputLimitReached, OutputDrained, CancelRequested, TimedOut, AuthorityLost  bool
}

// ShellCancelled is a cancellation's acknowledgement.
type ShellCancelled struct{ Status CancelStatus }

// ShellFailure is a classified failure of a ShellProcess call: its code, and
// whether the call was refused before any effect. Any other error is an
// unknown outcome.
type ShellFailure struct {
	Code    string
	Refused bool
}

func (f *ShellFailure) Error() string { return f.Code }

// ShellProcess is the one foreground process of one shell check: Start
// starts it at most once, Read reads it, and Cancel cancels it at most once.
type ShellProcess interface {
	Start(context.Context) (*ShellStarted, error)
	Read(context.Context) (*ShellRead, error)
	Cancel(context.Context) (*ShellCancelled, error)
}

// CheckShellCommand checks Process, of Kind, started as Operation; a cancel
// check cancels it as CancelOperation.
type CheckShellCommand struct {
	Process                    ShellProcess
	Kind                       ShellKind
	Operation, CancelOperation string
}

// CheckShellResult reports only bounded facts; it retains no raw output and
// creates no execution authority. A timeout after Start is always unknown.
type CheckShellResult struct {
	Status, Code, Operation, Handle, CancelOperation string
	Supervisor                                       SupervisorState
	GroupCleanup, DescendantCleanup                  Cleanup
	RootWaited, OutputDrained                        bool
}

// CheckShell starts the check's process once, cancels a cancel check's once
// it runs, and reads it every 25 ms until it ends or ctx does. It passes
// only on confirmed, bounded output; a refusal before Start fails; anything
// uncertain is unknown. It never retries a call.
func (v *Service) CheckShell(ctx context.Context, cmd CheckShellCommand) (*CheckShellResult, error) {
	result := CheckShellResult{Status: "unknown", Operation: cmd.Operation}
	if cmd.Process == nil {
		return &result, nil
	}
	out := v.checkShell(ctx, cmd, result)
	return &out, nil
}

func (v *Service) checkShell(ctx context.Context, cmd CheckShellCommand, result CheckShellResult) CheckShellResult {
	s := cmd.Process
	recordTerminal := func(out *ShellRead) {
		result.Supervisor = out.Supervisor
		result.RootWaited = out.RootWaited
		result.GroupCleanup = out.GroupCleanup
		result.DescendantCleanup = out.DescendantCleanup
		result.OutputDrained = out.OutputDrained
	}
	classify := func(err error) CheckShellResult {
		var failure *ShellFailure
		if !errors.As(err, &failure) || failure == nil {
			result.Code = "PROCESS_OUTCOME_UNKNOWN"
			return result
		}
		result.Code = failure.Code
		if failure.Refused && result.Handle == "" {
			result.Status = "fail"
		}
		return result
	}
	start, err := s.Start(ctx)
	if err != nil {
		return classify(err)
	}
	result.Handle = start.Handle
	if cmd.Kind == ShellCancel {
		read, err := s.Read(ctx)
		if err != nil {
			return classify(err)
		}
		if read == nil || read.Handle != start.Handle || read.State == ProcessUnknown {
			result.Code = "PROCESS_OUTCOME_UNKNOWN"
			return result
		}
		if read.State != ProcessRunning {
			recordTerminal(read)
			if (read.State != ProcessTerminal && read.State != ProcessExited) || read.RootState != RootExited || read.Supervisor != SupervisorExited || !read.RootWaited || read.GroupCleanup != CleanupConfirmed {
				result.Code = "PROCESS_OUTCOME_UNKNOWN"
				return result
			}
			result.Status, result.Code = "fail", "SELF_TEST_PROCESS_NOT_RUNNING"
			return result
		}
		result.CancelOperation = cmd.CancelOperation
		ack, err := s.Cancel(ctx)
		if err != nil {
			return classify(err)
		}
		if ack == nil || ack.Status != CancelRequested {
			result.Code = "PROCESS_OUTCOME_UNKNOWN"
			return result
		}
	}
	for {
		out, err := s.Read(ctx)
		if err != nil {
			return classify(err)
		}
		if out == nil || out.Handle != start.Handle || out.State == ProcessUnknown {
			result.Code = "PROCESS_OUTCOME_UNKNOWN"
			return result
		}
		if out.State != ProcessRunning {
			recordTerminal(out)
			if (out.State != ProcessTerminal && out.State != ProcessExited) || out.RootState != RootExited || out.Supervisor != SupervisorExited || !out.RootWaited || out.GroupCleanup != CleanupConfirmed || !out.OutputDrained || out.OutputLimitReached || out.AuthorityLost || out.TimedOut {
				result.Code = "PROCESS_OUTCOME_UNKNOWN"
				return result
			}
			if cmd.Kind == ShellQuick || cmd.Kind == ShellGitVersion {
				output, err := base64.StdEncoding.Strict().DecodeString(out.StdoutBase64)
				validOutput := cmd.Kind == ShellQuick && string(output) == "farol self-test\n" || cmd.Kind == ShellGitVersion && validGitVersion(output)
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
		timer, stop := v.timers.Timer(shellPoll)
		select {
		case <-ctx.Done():
			stop()
			result.Code = "PROCESS_OUTCOME_UNKNOWN"
			return result
		case <-timer:
		}
	}
}

// validGitVersion reports Git availability output only; it does not
// establish repository or hook behavior.
func validGitVersion(output []byte) bool {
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
