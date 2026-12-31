package session

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/pkg/envelope"
)

// refusal maps what a close ended with: only the owner's refusal is refused,
// and every other failure leaves the drain unconfirmed.
func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, session.Refused) {
		return &envelope.Outcome{Status: "refused", Code: string(session.Refused)}, nil
	}
	return &envelope.Outcome{Status: "unknown", Code: string(session.Unconfirmed)}, nil
}

// unread keeps a failed read unknown.
func unread(err error) (*envelope.Outcome, error) {
	return nil, err
}

// Unconfirmed answers every method of a fresh session whose claim is no longer
// confirmed, before and after its handler.
func Unconfirmed() *envelope.Outcome {
	return &envelope.Outcome{Status: "unknown", Code: "FRESH_SESSION_CLAIM_UNCONFIRMED"}
}
