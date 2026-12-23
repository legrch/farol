// Package conversation is the one owner of the saved ChatGPT conversation of a
// profile: what a start reads back, what a finished task leaves of it and what
// a reset removes. The desktop app shows what it answers and decides nothing.
//
// A change has three answers. A result is done: what it says is durable. A
// failure of kind failure.Refused wrote nothing. One of kind failure.Unknown
// may have written. After a record that could not be read or saved the profile
// knows nothing of its conversation until the next start, so nothing is read
// again and no write is repeated.
package conversation

import (
	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/domain/conversation"
	domainowner "github.com/legrch/farol/modules/chat/domain/owner"
)

// Dependencies are a Service's ports; all are required.
type Dependencies struct {
	// Gate is held for one whole command, so that the record and what is known
	// of it change together.
	Gate    domainowner.Gate
	Records repo.SavedConversationStore
	// Shared is the one-shot operation whose conversation the record may miss.
	Shared repo.SharedOperation
	Clock  client.Clock
	Log    client.Log
}

// Service owns the saved conversation of one profile for one run of the app.
type Service struct {
	parts Dependencies
	// The gate guards the fields below.
	recovered bool
	// fixtureOrigin is what the start named; a save is held to it too.
	fixtureOrigin string
	saved         conversation.Saved
}

// Known is what the desktop app shows of the conversation: its view, what a
// task reports of it and why a new task is not admitted over its record.
type Known struct {
	State, Continuity conversation.View
	Refusal           conversation.Refusal
}

func (s *Service) known() Known {
	return Known{State: s.saved.State(), Continuity: s.saved.Continuity(), Refusal: s.saved.Refusal(false)}
}

// New is inert: it calls no port.
func New(parts Dependencies) (*Service, error) {
	if parts.Gate == nil || parts.Records == nil || parts.Shared == nil || parts.Clock == nil || parts.Log == nil {
		return nil, ErrDependencies
	}
	return &Service{parts: parts}, nil
}
