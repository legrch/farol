package session

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func roundTripAdmission(v any, _ session.Binding) ([]byte, error) {
	a, err := DecodeAdmission(v)
	if err != nil {
		return nil, err
	}
	return EncodeAdmission(a)
}
