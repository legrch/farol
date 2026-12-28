package selftest

// ProcessState is a self-test shell check process's state.
type ProcessState string

// The process states a shell check reads.
const (
	ProcessRunning  ProcessState = "running"
	ProcessTerminal ProcessState = "terminal"
	ProcessExited   ProcessState = "exited"
	ProcessUnknown  ProcessState = "unknown"
)

// SupervisorState is the state of a check process's supervisor.
type SupervisorState string

// The supervisor states a shell check reads.
const (
	SupervisorRunning SupervisorState = "running"
	SupervisorExited  SupervisorState = "exited"
	SupervisorUnknown SupervisorState = "unknown"
)

// RootState is the state of a check process's root.
type RootState string

// The root states a shell check reads.
const (
	RootRunning RootState = "running"
	RootExited  RootState = "exited"
)

// Cleanup is the state of a check process group's or its
// descendants' cleanup.
type Cleanup string

// The cleanup states a shell check reads.
const (
	CleanupPending    Cleanup = "pending"
	CleanupConfirmed  Cleanup = "confirmed"
	CleanupUnverified Cleanup = "unverified"
)

// CancelStatus is a check process cancellation's acknowledgement.
type CancelStatus string

// The cancellation acknowledgements a shell check reads.
const (
	CancelRequested       CancelStatus = "requested"
	CancelAlreadyTerminal CancelStatus = "already_terminal"
	CancelUnknown         CancelStatus = "unknown"
)

// ShellStarted is a started check process's handle.
type ShellStarted struct{ Handle string }

// ShellRead is one read of a check process from offset zero of each
// stream: exactly the facts a shell check classifies.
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

// ShellCancelled is a check process cancellation's acknowledgement.
type ShellCancelled struct{ Status CancelStatus }
