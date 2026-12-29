package session

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func roundTripLease(v any, _ session.Binding) ([]byte, error) {
	l, err := DecodeLease(v)
	if err != nil {
		return nil, err
	}
	return EncodeLease(l)
}
