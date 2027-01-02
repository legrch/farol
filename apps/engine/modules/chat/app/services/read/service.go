// Package read owns the read-only ChatGPT task from the picked file to its one
// Send: it admits the read intent, reads the file, writes the prompt, holds the
// preview, records the confirmed account and sends the message, in that order.
// What may be previewed and for how long is the prepared task's own rule, the
// read intent is Computer's and the turn is Chat's: each is asked through its
// port, and none of them is asked twice for the same effect. Only the taking
// back of an intent may be asked again: its owner answers a repeat from its
// record.
//
// A failure of kind failure.Refused sent nothing. One of kind failure.Unknown
// may have, or left an intent admitted.
package read

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// errDependencies refuses a service without one of its ports.
var errDependencies = errors.New("the read-only task service needs all its ports")

// Deps are a Service's ports; all are required.
type Deps struct {
	// Previews holds the one preview for one command at a time.
	Previews capabilityport.Previews
	Tasks    capabilityport.Prepared
	Intents  peerport.ReadIntents
	Models   capabilityport.ModelResolver
	Sender   capabilityport.Sender
	Clock    clientport.AccountClock
	NewID    func() (string, error)
}

// Service holds the read-only preview of one running core.
type Service struct {
	parts Deps
}

// New is inert: it calls no port.
func New(parts Deps) (*Service, error) {
	if parts.Previews == nil || parts.Tasks == nil || parts.Intents == nil || parts.Models == nil || parts.Sender == nil || parts.Clock == nil || parts.NewID == nil {
		return nil, errDependencies
	}
	return &Service{parts: parts}, nil
}

func (s *Service) discard(ctx context.Context, held *capabilityport.Preview) error {
	if err := s.withdraw(ctx, held); err != nil {
		return err
	}
	s.forget(ctx, held.ID)
	return nil
}

// forget lets the task go. It has no copy and no record, so nothing is owed: one
// that was not let go is over after its ten minutes.
func (s *Service) forget(ctx context.Context, id string) {
	_, _ = s.parts.Tasks.Cancel(ctx, capabilityport.CancelParams{
		ID:         id,
		KeepRecord: true,
	})
}

// withdraw takes the intent back. After a failure it may be asked again, and
// the preview is not sent meanwhile: the intent's owner withdraws it once and
// answers every later question from what it knows.
func (s *Service) withdraw(ctx context.Context, held *capabilityport.Preview) error {
	held.Kept = true
	operation, err := s.parts.NewID()
	if err != nil {
		return domain.ErrReadReview
	}
	if err := s.parts.Intents.Withdraw(ctx, peerport.WithdrawParams{
		Operation: operation,
		Receipt:   held.Receipt,
	}); err != nil {
		return domain.ErrReadReview
	}
	held.Kept = false
	return nil
}
