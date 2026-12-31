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

// Answers says whether the original is the one kept for the summary asked for.
func (o Original) Answers(ask SummaryAsk) bool {
	return ask.Binding == o.Binding && ask.Request.OperationID == o.OperationID &&
		ask.Request.Source == o.Source && ask.Request.SourceBoundary == o.SourceBoundary
}
