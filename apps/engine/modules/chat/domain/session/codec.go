package session

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
)

// Value is the session in the key order of its record.
func (s Session) Value() codec.Object {
	var operation, last any
	if o := s.Operation; o != nil {
		operation = append(o.Request.Value(),
			codec.Member{Name: "sourceEpoch", Value: float64(o.SourceEpoch)}, codec.Member{Name: "summaryDispatch", Value: string(o.SummaryDispatch)},
			codec.Member{Name: "checkpointId", Value: orNull(o.CheckpointID)}, codec.Member{Name: "hostContextRef", Value: orNull(o.HostContextRef)})
	}
	if s.LastCompletedRequest != nil {
		last = s.LastCompletedRequest.Value()
	}
	return codec.Object{
		{Name: "binding", Value: s.Binding.Value()}, {Name: "epoch", Value: float64(s.Epoch)}, {Name: "phase", Value: string(s.Phase)},
		{Name: "operation", Value: operation}, {Name: "lastCheckpointId", Value: orNull(s.LastCheckpointID)},
		{Name: "lastCompletedOperationId", Value: orNull(s.LastCompletedOperationID)},
		{Name: "lastCompletedRequest", Value: last}, {Name: "blockedCode", Value: orNull(s.BlockedCode)},
	}
}

// Read reads the record schema of a session. A record written before the
// completed request was kept has no such key.
func Read(value any) (Session, bool) {
	f, ok := Fields(value, "binding", "epoch", "phase", "operation", "lastCheckpointId", "lastCompletedOperationId", "lastCompletedRequest?", "blockedCode")
	if !ok {
		return Session{}, false
	}
	var s Session
	var valid [7]bool
	s.Binding, valid[0] = ReadBinding(f["binding"])
	s.Epoch, valid[1] = Positive(f["epoch"])
	phase, _ := f["phase"].(string)
	s.Phase = Phase(phase)
	valid[2] = s.Phase.Valid()
	s.Operation, valid[3] = readOperation(f["operation"])
	s.LastCheckpointID, valid[4] = Nullable(f["lastCheckpointId"], identity)
	s.LastCompletedOperationID, valid[5] = Nullable(f["lastCompletedOperationId"], identity)
	s.BlockedCode, valid[6] = Nullable(f["blockedCode"], identity)
	if valid != [7]bool{true, true, true, true, true, true, true} {
		return Session{}, false
	}
	if raw := f["lastCompletedRequest"]; raw != nil {
		last, ok := ReadRequest(raw)
		if !ok || s.LastCompletedOperationID == nil || *s.LastCompletedOperationID != last.OperationID {
			return Session{}, false
		}
		s.LastCompletedRequest = &last
	}
	return s, true
}
