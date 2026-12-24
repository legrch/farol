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
	// setAside is set where this run has to say that a record was set aside,
	// told once it is kept that the owner was told.
	setAside, told bool
}

func (s *Service) known() client.Known {
	return client.Known{State: s.saved.State(), Continuity: s.saved.Continuity(), Refusal: s.saved.Refusal(false)}
}

// New is inert: it calls no port.
func New(parts Dependencies) (*Service, error) {
	if parts.Gate == nil || parts.Records == nil || parts.Shared == nil || parts.Clock == nil || parts.Log == nil {
		return nil, ErrDependencies
	}
	return &Service{parts: parts}, nil
}
