package process

// MaximumOutput bounds the captured bytes of one process.
const MaximumOutput = 4 * 1024 * 1024

// WindowBytes bounds the bytes of one stream that one read answers.
const WindowBytes = 64 * 1024

// OutputChunkBytes is the size of the pieces a published stream is stored in;
// the last one of a stream may be shorter.
const OutputChunkBytes = 32 * 1024

// OutputChunk names one stored piece of a published stream, "stdout" or
// "stderr", by the digest of its bytes.
type OutputChunk struct {
	Stream string
	Offset uint64
	Bytes  uint32
	SHA256 [32]byte
}

type State string

const (
	Running  State = "running"
	Terminal State = "terminal"
	// Exited preserves a known supervised command result without claiming that
	// all descendants have stopped. Unknown native operations remain Unknown.
	Exited  State = "exited"
	Unknown State = "unknown"
)

type RootState string

const (
	RootRunning RootState = "running"
	RootExited  RootState = "exited"
)

type Cleanup string

const (
	CleanupPending    Cleanup = "pending"
	CleanupConfirmed  Cleanup = "confirmed"
	CleanupUnverified Cleanup = "unverified"
)

// SupervisorState describes the original execution owner, not its descendants.
// Empty retains the legacy route without a supervisor witness. Exited requires
// the original helper Wait and its complete, unfenced root/output report.
type SupervisorState string

const (
	SupervisorRunning SupervisorState = "running"
	SupervisorExited  SupervisorState = "exited"
	SupervisorUnknown SupervisorState = "unknown"
)

type Observation struct {
	Supervisor                                                                  SupervisorState
	Handle                                                                      string
	Root                                                                        RootState
	Waited                                                                      bool
	ExitCode                                                                    *int
	ExitSignal                                                                  int
	GroupCleanup, DescendantCleanup                                             Cleanup
	Stdout, Stderr                                                              []byte
	StdoutOffset, StderrOffset, StdoutNext, StderrNext                          uint64
	StdoutBytes, StderrBytes                                                    uint64
	OutputLimitReached, OutputDrained, CancelRequested, TimedOut, AuthorityLost bool
	// EndedLeftRunning is a command that ended by itself and left processes
	// running, which its supervisor ended. Only a supervisor that saw it says
	// so; it is not stored, so false proves nothing.
	EndedLeftRunning bool
}

// Completion of the execution owner and cleanup of descendants are independent.
// Only the old positive cohort witness yields Terminal. Exited preserves actual
// code/output after known supervisor exit, leaving cleanup explicitly unverified.
func (o Observation) Completed() State {
	if o.Root != RootExited || !o.Waited || !o.OutputDrained ||
		o.Supervisor == SupervisorRunning || o.Supervisor == SupervisorUnknown {
		return Unknown
	}
	if o.GroupCleanup == CleanupConfirmed && o.DescendantCleanup == CleanupConfirmed {
		return Terminal
	}
	final := func(c Cleanup) bool { return c == CleanupConfirmed || c == CleanupUnverified }
	if o.Supervisor == SupervisorExited && final(o.GroupCleanup) && final(o.DescendantCleanup) {
		return Exited
	}
	return Unknown
}
