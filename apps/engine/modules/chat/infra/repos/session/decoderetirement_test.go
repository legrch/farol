package session

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func roundTripRetirement(v any, b session.Binding) ([]byte, error) {
	r, err := DecodeRetirement(v, b)
	if err != nil {
		return nil, err
	}
	return EncodeRetirement(r)
}

func looseRetirement(value any) Retirement {
	f := members(value)
	return Retirement{OperationID: str(f["operationId"]), Binding: looseBinding(f["binding"]), Epoch: number(f["epoch"]), SourceCursor: str(f["sourceCursor"])}
}

func retirementValue(r Retirement) codec.Object {
	return codec.Object{
		{Name: "schemaVersion", Value: 1.0}, {Name: "operationId", Value: r.OperationID},
		{Name: "binding", Value: r.Binding.Value()}, {Name: "epoch", Value: float64(r.Epoch)},
		{Name: "sourceCursor", Value: r.SourceCursor},
	}
}

// EncodeRetirement writes the record as the versions that stored it did.
func EncodeRetirement(retirement Retirement) ([]byte, error) {
	read, ok := readRetirement(retirementValue(retirement))
	if !ok {
		return nil, Code(retirementCode + "_INVALID")
	}
	return body(retirementCode, retirementKind, "retirement", retirementValue(read))
}
