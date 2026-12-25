package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// EvidenceGap names one thing the stored items of a turn do not settle.
type EvidenceGap string

// The first three are in every answer: what is read settles none of them.
const (
	// A command writes files without a file change item, and a change that failed
	// can leave some written, so the paths given are never all that changed.
	GapChangedPaths EvidenceGap = "changed_paths"
	// What a command ran is not read, so which commands checked anything is not
	// known.
	GapCommandLines EvidenceGap = "command_lines"
	// A command still running when the turn ends is listed only once it ends, and
	// nothing proves that stored history keeps every command and change, so none
	// counted does not mean none happened.
	GapHistory EvidenceGap = "history_completeness"
	// Some command has no exit code.
	GapExitCodes EvidenceGap = "exit_codes"
	// Some item of a kind not read may have done work.
	GapOtherItems EvidenceGap = "other_items"
	// A bound was reached: counts are lower bounds or commands or paths are left
	// out.
	GapTruncated EvidenceGap = "truncated"
)

// ReportedCommand is one command item. ReportedExitCode is what the provider
// stored and means something only with HasExitCode.
type ReportedCommand struct {
	ReportedExitCode int
	HasExitCode      bool
}

// TurnEvidence is what stored history shows of the work of one ended turn. What
// it calls reported is as the provider stored it: Farol has seen no process exit
// and has looked at no file. A path is a file name of the owner's project,
// relative to the writer root, and may name a file that a move or a delete took
// away. It holds no other vendor text: no file content, diff, command line or
// output.
type TurnEvidence struct {
	Reference        task.Reference
	Lifecycle        task.Lifecycle
	ReportedCommands []ReportedCommand // the first ones, in stored order
	CommandCount     int
	// ReportedPaths holds distinct names of completed file changes, in stored
	// order and up to a bound. A move names both its old and its new one.
	ReportedPaths []string
	// UnnamedPathCount counts the mentions of a path that is not given: outside
	// the writer root, not a printable name of a bounded length, or past the
	// bound.
	UnnamedPathCount int
	FileChangeCount  int // file change items, applied or not
	// FailedFileChangeCount is those marked failed. Some of the files of one may
	// have been written, and none of them is named.
	FailedFileChangeCount int
	OtherCount            int
	Gaps                  []EvidenceGap
}

// EvidenceReader reads the evidence of one exact ended turn and sends nothing. A
// running turn is task.ErrState, and a turn that cannot be read task.ErrUnknown.
// One reply too large for the transport ends the client's connection, so it is
// asked of a client opened for this read alone. Where ctx has a deadline, a
// reader ends early enough to be closed and its caller to answer.
type EvidenceReader interface {
	Evidence(ctx context.Context, binding task.Binding, at task.Reference) (TurnEvidence, error)
}
