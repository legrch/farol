package session

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	retirementKind     = "context_retirement"
	retirementCode     = "CONTEXT_RETIREMENT"
	retirementMismatch = Code("CONTEXT_RETIREMENT_BINDING_MISMATCH")
)

type Retirement = session.Retirement

func readRetirement(value any) (Retirement, bool) {
	f, ok := session.Fields(value, "schemaVersion", "operationId", "binding", "epoch", "sourceCursor")
	if !ok || f["schemaVersion"] != 1.0 {
		return Retirement{}, false
	}
	var r Retirement
	var valid [4]bool
	r.OperationID, valid[0] = session.Text(f["operationId"], identityLimit)
	r.Binding, valid[1] = session.ReadBinding(f["binding"])
	r.Epoch, valid[2] = session.Positive(f["epoch"])
	r.SourceCursor, valid[3] = session.Text(f["sourceCursor"], cursorLimit)
	return r, valid == [4]bool{true, true, true, true}
}

func DecodeRetirement(value any, binding session.Binding) (Retirement, error) {
	f, ok := wrapped(value, retirementKind, "retirement")
	var r Retirement
	if ok {
		r, ok = readRetirement(f["retirement"])
	}
	if !ok {
		return Retirement{}, fault(value, retirementCode)
	}
	if r.Binding != binding {
		return Retirement{}, retirementMismatch
	}
	return r, nil
}
