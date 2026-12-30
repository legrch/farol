package process

// MaximumOutput bounds the captured bytes of one process.
const MaximumOutput = 4 * 1024 * 1024

// MaximumPosition keeps absolute byte positions exact in desktop and chat.
const MaximumPosition = 1<<53 - 1

// Position maps an absolute cursor to the retained bytes. Tail selects the
// last page. A cursor overtaken by the writer starts at the oldest byte left.
func Position(cursor, dropped, retained uint64, tail bool) uint64 {
	if tail {
		return max(retained, WindowBytes) - WindowBytes
	}
	return max(cursor, dropped) - dropped
}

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

// CancelStatus is what a cancellation request was answered with.
type CancelStatus string

const (
	CancelStatusRequested       CancelStatus = "requested"
	CancelStatusAlreadyTerminal CancelStatus = "already_terminal"
	CancelStatusUnknown         CancelStatus = "unknown"
)

type Observation struct {
	Supervisor                                         SupervisorState
	Handle                                             string
	Root                                               RootState
	Waited                                             bool
	ExitCode                                           *int
	ExitSignal                                         int
	GroupCleanup, DescendantCleanup                    Cleanup
	Stdout, Stderr                                     []byte
	StdoutOffset, StderrOffset, StdoutNext, StderrNext uint64
	// Counts and offsets are relative to the retained stream.
	StdoutDropped, StderrDropped                                                uint64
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

// Coherent reports that the facts do not contradict each other, whatever state
// is claimed over them: every closed value is a known one, a running root has no
// end and no confirmed cleanup, an exited one has exactly one end and no pending
// cleanup, and an exited supervisor has a waited root and all its output.
func (o Observation) Coherent() bool {
	switch o.Supervisor {
	case "", SupervisorRunning, SupervisorUnknown:
	case SupervisorExited:
		if o.Root != RootExited || !o.Waited || !o.OutputDrained {
			return false
		}
	default:
		return false
	}
	known := func(c Cleanup) bool { return c == CleanupPending || c == CleanupConfirmed || c == CleanupUnverified }
	if !known(o.GroupCleanup) || !known(o.DescendantCleanup) {
		return false
	}
	switch o.Root {
	case RootRunning:
		return !o.Waited && o.ExitCode == nil && o.ExitSignal == 0 && o.GroupCleanup != CleanupConfirmed && o.DescendantCleanup != CleanupConfirmed
	case RootExited:
		return o.Waited && (o.ExitCode != nil && *o.ExitCode >= 0 && *o.ExitCode <= 255 && o.ExitSignal == 0 || o.ExitCode == nil && o.ExitSignal > 0 && o.ExitSignal <= 128) &&
			o.GroupCleanup != CleanupPending && o.DescendantCleanup != CleanupPending
	default:
		return false
	}
}

// Consistent reports that coherent facts allow state. A completion is allowed
// only where Completed proves it, and Unknown claims nothing.
func (o Observation) Consistent(state State) bool {
	if !o.Coherent() {
		return false
	}
	switch state {
	case Unknown:
		return true
	case Terminal, Exited:
		return o.Completed() == state
	case Running:
		// Root exit can precede the original supervisor Wait. That is still a
		// live observation, whose cleanup facts are independent and unverified.
		if o.Root == RootExited {
			return o.Supervisor == SupervisorRunning
		}
		return o.Supervisor != SupervisorUnknown && o.GroupCleanup != CleanupUnverified && o.DescendantCleanup != CleanupUnverified
	default:
		return false
	}
}
