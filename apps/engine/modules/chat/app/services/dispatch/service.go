// Package dispatch owns what the next page step of a turn is, and the order in
// which a queued turn gets its page and is sent: once. A turn whose Send was asked
// for is never sent again, whatever came of it, and a turn that found no free page
// stays queued for a later call.
package dispatch

import (
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Step bounds one page step. The browser exchange refuses more than 15 seconds.
const Step = 12 * time.Second

var (
	// ErrDependencies refuses a service without one of its ports.
	ErrDependencies = errors.New("the dispatch service needs all its ports")
	// ErrCrossed: a second page was given to a turn that has one.
	ErrCrossed = errors.New("chat_dispatch_crossed")
)

// Dependencies are a Service's ports; all are required.
type Dependencies struct {
	// Gate guards the attempts. It is never held over a page step.
	Gate  domainowner.Gate
	Turns client.Turns
	Clock client.AccountClock
}

// Service drives the turns of one Chat owner to their Send and their end.
type Service struct {
	parts Dependencies
	// busy: a page step is under way.
	busy bool
	// sending is the turn whose Send is under way, empty for none.
	sending string
	// attempts holds every turn that was given to its Send, and what came of it.
	attempts map[string]error
	// reserved holds the turns that have a page and were not sent. Only the step
	// under way touches it.
	reserved map[string]bool
}

// New is inert: it calls no port.
func New(parts Dependencies) (*Service, error) {
	if parts.Gate == nil || parts.Turns == nil || parts.Clock == nil {
		return nil, ErrDependencies
	}
	return &Service{parts: parts, attempts: make(map[string]error), reserved: make(map[string]bool)}, nil
}
