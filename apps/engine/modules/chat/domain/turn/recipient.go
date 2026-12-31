package turn

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// Recipient names either the owner's preview or the exact turn of a run.
// Their operation IDs may coincide. They never authorize one another.
type Recipient struct {
	preview string
	run     Identity
}

func Human(preview string) Recipient {
	return Recipient{preview: preview}
}

func Run(identity Identity) Recipient {
	return Recipient{run: identity}
}

// Question is the one send shared by a preview and a scheduled turn. The
// recipient is fixed before the caller can request a durable send intent.
type Question struct {
	to   Recipient
	sent bool
}

func Prepare(to Recipient) (Question, error) {
	if to.preview != "" {
		if !uuid.V4(to.preview) || to.run != (Identity{}) {
			return Question{}, domain.ErrTurnInvalid
		}
	} else if !to.run.valid() {
		return Question{}, domain.ErrTurnInvalid
	}
	return Question{to: to}, nil
}

func (q Question) OperationID() string {
	if q.to.preview != "" {
		return q.to.preview
	}
	return q.to.run.OperationID
}

func (q Question) Sent() bool { return q.sent }

func (q Question) Recipient() Recipient { return q.to }

// Dispatch returns a candidate. Only the writer that commits its intent can send.
func (q Question) Dispatch(to Recipient) (Question, error) {
	if q.to == (Recipient{}) || q.to != to {
		return q, domain.ErrTurnCorrelation
	}
	if q.sent {
		return q, domain.ErrTurnTransition
	}
	q.sent = true
	return q, nil
}
