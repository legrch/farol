// Package conversation is the one owner of the saved ChatGPT conversation of a
// profile: what a start reads back, what a finished task leaves of it and what
// a reset removes. The desktop app shows what it answers and decides nothing.
//
// A change has three answers. A result is done: what it says is durable. A
// failure of kind failure.Refused wrote nothing. One of kind failure.Unknown
// may have written. The one exception is a start that fails after it set the
// record aside: the file has another name then, which a later answer or the next
// start says. After a record that could not be read or saved the profile
// knows nothing of its conversation until the next start, so nothing is read
// again and no write is repeated.
package conversation

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Dependencies are a Service's ports; all are required.
type Dependencies struct {
	// Previews holds the read-only lane without keeping its gate locked.
	Previews capability.Previews
	Settings peer.ConversationSettings
	// Gate guards the record and what is known of it together.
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
	// said records that a response carried the notice. Only a proven refusal
	// leaves the acknowledgment open for another attempt in this run.
	setAside, said, noticeClosed bool
}

func (s *Service) known() conversation.Known {
	return conversation.Known{State: s.saved.State(), Continuity: s.saved.Continuity(), Refusal: s.saved.Refusal(false)}
}

// New is inert: it calls no port.
func New(parts Dependencies) (*Service, error) {
	if parts.Previews == nil || parts.Settings == nil || parts.Gate == nil || parts.Records == nil || parts.Shared == nil || parts.Clock == nil || parts.Log == nil {
		return nil, errDependencies
	}
	return &Service{parts: parts}, nil
}
