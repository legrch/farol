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
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	rules "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
)

// errDependencies refuses a service without one of its ports.
var errDependencies = errors.New("the read-only task service needs all its ports")

// Dependencies are a Service's ports; all are required.
type Dependencies struct {
	// Gate guards the held preview. It is never held over a port, so that a Send
	// that waits for the page holds nobody up.
	Gate    domainowner.Gate
	Tasks   client.ReadTasks
	Intents peer.ReadIntents
	Models  client.ModelResolver
	Sender  client.Sender
	Clock   client.AccountClock
	NewID   func() (string, error)
}

// Service holds the read-only preview of one running core.
type Service struct {
	parts Dependencies
	// The gate guards the fields below.
	held *preview
	// busy: a command that asks a port is under way.
	busy bool
}

// preview is the one read-only task that may still be sent, or was.
type preview struct {
	id      string
	receipt peer.ReadReceipt
	prompt  string
	// approval is the one confirmation asked for, and what came of it.
	approval *approval
	// kept: a withdrawal failed, so the intent may still be admitted.
	kept bool
	// given: the preview was given to its Send and is not withdrawn any more.
	given bool
}

// New is inert: it calls no port.
func New(parts Dependencies) (*Service, error) {
	if parts.Gate == nil || parts.Tasks == nil || parts.Intents == nil || parts.Models == nil || parts.Sender == nil || parts.Clock == nil || parts.NewID == nil {
		return nil, errDependencies
	}
	return &Service{parts: parts}, nil
}

// take reserves the service for one command and names the held preview. A
// second command is refused instead of kept waiting: it may arrive on the one
// reader that the first one's page answers need.
func (s *Service) take() (*preview, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if s.busy {
		return nil, rules.ErrBusy
	}
	s.busy = true
	return s.held, nil
}

// release ends the command and keeps the preview it leaves, nil for none.
func (s *Service) release(held *preview) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.held, s.busy = held, false
}

// withdraw takes the intent back. After a failure it may be asked again, and
// the preview is not sent meanwhile: the intent's owner withdraws it once and
// answers every later question from what it knows.
func (s *Service) withdraw(ctx context.Context, held *preview) error {
	held.kept = true
	operation, err := s.parts.NewID()
	if err != nil {
		return rules.ErrReview
	}
	if err := s.parts.Intents.Withdraw(ctx, operation, held.receipt); err != nil {
		return rules.ErrReview
	}
	held.kept = false
	return nil
}

// budget is how long a promotion may take for its turn to be sent by the same
// command: with both page steps the answer still arrives in time. A turn that
// is queued later than that is sent by the next question about it.
const budget = 4 * time.Second
