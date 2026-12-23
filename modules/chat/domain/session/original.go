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
