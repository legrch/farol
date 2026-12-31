package session

// Dispatch is what is known of the summary request of a compaction.
type Dispatch string

const (
	NotObserved    Dispatch = "not_observed"
	Observed       Dispatch = "observed"
	ResultReceived Dispatch = "result_received"
)

func (d Dispatch) Valid() bool {
	return d == NotObserved || d == Observed || d == ResultReceived
}

// Operation is the compaction a session is in.
type Operation struct {
	Request
	SourceEpoch     int64
	SummaryDispatch Dispatch
	CheckpointID    *string
	HostContextRef  *string
}

func readOperation(value any) (*Operation, bool) {
	if value == nil {
		return nil, true
	}
	f, ok := Fields(value, "operationId", "source", "sourceBoundary", "sourceEpoch", "summaryDispatch", "checkpointId", "hostContextRef")
	if !ok {
		return nil, false
	}
	var o Operation
	var valid [5]bool
	o.Request, valid[0] = readRequest(f)
	o.SourceEpoch, valid[1] = Positive(f["sourceEpoch"])
	dispatch, _ := f["summaryDispatch"].(string)
	o.SummaryDispatch = Dispatch(dispatch)
	valid[2] = o.SummaryDispatch.Valid()
	o.CheckpointID, valid[3] = Nullable(f["checkpointId"], identity)
	o.HostContextRef, valid[4] = Nullable(f["hostContextRef"], identity)
	return &o, valid == [5]bool{true, true, true, true, true}
}

// operation replaces the open operation with a changed copy.
func (s Session) operation(change func(*Operation)) Session {
	o := *s.Operation
	change(&o)
	s.Operation = &o
	return s
}
