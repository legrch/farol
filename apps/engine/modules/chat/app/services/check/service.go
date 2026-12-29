// Package check is the one owner of the check that the owner starts by hand: its
// message, whether it may be sent and what is kept of it. Computer says whether
// its connection can carry the check. The desktop app decides that the page is
// ready, drives the page and says how it ended.
//
// One check is held. A failure of kind failure.Refused wrote and permitted
// nothing; one of kind failure.Unknown may have written. After one that may have
// written no further check begins in this process: the next start reads what is
// stored.
package check

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

var (
	// ErrUnread preserves the shared result until the owner clears it.
	ErrUnread = failure.New(failure.Refused, "CHATGPT_TASK_RESULT_UNREAD")
	// ErrUnavailable: nothing was done, and no more is known.
	ErrUnavailable = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_FAILED")
	// ErrUnconfirmed: something may be stored, so no Send follows.
	ErrUnconfirmed = failure.New(failure.Unknown, "CHATGPT_TASK_JOURNAL_FAILED")
	// ErrChanged: the connection or its app is not the one the check is about.
	// Nothing was done.
	ErrChanged = failure.New(failure.Refused, "CONNECTOR_APP_VERIFICATION_STATE_CHANGED")
	// ErrDependencies refuses a service without one of its ports.
	ErrDependencies = errors.New("the check service needs all its ports")
)

// Dependencies are a Service's ports; all are required.
type Dependencies struct {
	// Gate is held for one whole command, its ledger step included.
	Gate        domainowner.Gate
	Ledger      client.Attempts
	Connections peer.Connections
}

// Service holds the check of one running core.
type Service struct {
	parts Dependencies
	// The gate guards the fields below.
	held string
	// over is the connection that the held check is about.
	over peer.Connection
	// intended: the intent of the held check is stored, and its Send permitted.
	intended bool
	// The refusal of the current attempt, known here even if the window lost it.
	intentCause string
	// doubted: what the ledger holds of a check is not known.
	doubted bool
}

// New is inert: it calls no port.
func New(parts Dependencies) (*Service, error) {
	if parts.Gate == nil || parts.Ledger == nil || parts.Connections == nil {
		return nil, ErrDependencies
	}
	return &Service{parts: parts}, nil
}

// lock takes the gate for a command that is still wanted.
func (s *Service) lock(ctx context.Context) (unlock func(), err error) {
	s.parts.Gate.Lock()
	if ctx.Err() != nil {
		s.parts.Gate.Unlock()
		return nil, ErrUnavailable
	}
	return s.parts.Gate.Unlock, nil
}

// failed keeps what a step that was not done leaves unknown. Only a proven
// refusal leaves nothing.
func (s *Service) failed(err error) error {
	var own *failure.Error
	if !errors.As(err, &own) || own.Kind() != failure.Refused {
		s.doubted = true
	}
	return err
}
