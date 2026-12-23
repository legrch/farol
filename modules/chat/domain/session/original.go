package session

// Variant is the shape of a compaction's original history.
type Variant string

const (
	ReplacementHistory Variant = "unary_replacement_history"
	CompactionItem     Variant = "streamed_compaction_item"
)

// Original is the history a compaction was asked to replace, kept as it
// arrived.
type Original struct {
	OperationID    string
	Binding        Binding
	Source         Source
	SourceBoundary string
	Variant        Variant
	History        []any
}

// HostCompaction is one compaction request of the host, already parsed from its
// wire.
type HostCompaction struct {
	Variant                   Variant
	ThreadID, TurnID, ModelID string
	SourceBoundary            string
	History                   []any
}

// HandoffLimits bound the replacement a host is handed: the checkpoint inside
// it, the recent messages kept beside it, the whole of it and the prompt of the
// turn after it.
type HandoffLimits struct {
	Content, RetainedTail, Handoff, NextPrompt int
}

// Replay is what a turn's input says about a compaction it carries: the
// checkpoint and the shape it came in, or the code that says why none was read.
type Replay struct {
	Code       string
	Origin     Variant
	Checkpoint Envelope
}
