package session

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

// Abandoned reports that an admitted compaction left nothing: the session is
// active again at the epoch it was admitted for, so its summary never left and
// no later call takes it up.
func (s Session) Abandoned(a Admission) bool {
	return s.phase == Active && s.operation == nil && s.binding == a.Binding && s.epoch == a.SourceEpoch
}

// Grant is the hold on the admission of one session.
type Grant struct {
	SessionKey string
	Token      string
}

// Admitted is the answer to asking for a compaction: a grant with its
// admission, a conflict, or neither when another holds the session.
type Admitted struct {
	Grant     *Grant
	Admission Admission
	Conflict  Conflict
}
