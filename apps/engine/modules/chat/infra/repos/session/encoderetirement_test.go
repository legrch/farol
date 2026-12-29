package session

import (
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
