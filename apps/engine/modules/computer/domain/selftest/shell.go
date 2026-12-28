package selftest

import "github.com/legrch/farol/apps/engine/modules/computer/domain/process"

// ShellStarted is a started check process's handle.
type ShellStarted struct{ Handle string }

// ShellRead is one read of a check process from offset zero of each
// stream: exactly the facts a shell check classifies.
type ShellRead struct {
	Handle                                                                       string
	State                                                                        process.State
	RootState                                                                    process.RootState
	Supervisor                                                                   process.SupervisorState
	RootWaited                                                                   bool
	ExitCode                                                                     *int
	ExitSignal                                                                   int
	GroupCleanup, DescendantCleanup                                              process.Cleanup
	StdoutBase64, StderrBase64                                                   string
	StdoutOffset, StderrOffset, StdoutNext, StderrNext, StdoutBytes, StderrBytes uint64
	OutputLimitReached, OutputDrained, CancelRequested, TimedOut, AuthorityLost  bool
}

// ShellCancelled is a check process cancellation's acknowledgement.
type ShellCancelled struct{ Status process.CancelStatus }
