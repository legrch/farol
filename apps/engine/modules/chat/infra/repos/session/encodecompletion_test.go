package session

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func roundTripCompletion(v any, b session.Binding) ([]byte, error) {
	c, err := DecodeCompletion(v, b, "operation-1")
	if err != nil {
		return nil, err
	}
	return EncodeCompletion(c)
}
