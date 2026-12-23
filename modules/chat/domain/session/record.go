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

// Admission is the one compaction admitted for an epoch and a boundary.
type Admission struct {
	Binding     Binding
	SourceEpoch int64
	Request     Request
}

// Conflict is how a compaction differs from the one admitted before.
type Conflict string

const (
	BindingConflict Conflict = "binding"
	EpochConflict   Conflict = "epoch"
	RequestConflict Conflict = "request"
)

// Conflict is empty when asked is the admitted compaction.
func (a Admission) Conflict(asked Admission) Conflict {
	switch {
	case a.Binding != asked.Binding:
		return BindingConflict
	case a.SourceEpoch != asked.SourceEpoch:
		return EpochConflict
	case a.Request != asked.Request:
		return RequestConflict
	}
	return ""
}

// Grant is the hold on the admission of one session.
type Grant struct{ SessionKey, Token string }

// Admitted is the answer to asking for a compaction: a grant with its
// admission, a conflict, or neither when another holds the session.
type Admitted struct {
	Grant     *Grant
	Admission Admission
	Conflict  Conflict
}
