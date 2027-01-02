// Package retained is the one owner of the saved ChatGPT conversation of a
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
package retained

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// The codes are the desktop app's own words.
var (
	// ErrUnavailable: no more is known. Nothing was written, except that a start
	// may have set its record aside before it failed.
	ErrUnavailable = failure.New(failure.Refused, "CHATGPT_CONVERSATION_STATE_FAILED")
	// errUnconfirmed: the record may or may not have changed. It is never
	// answered as done or as refused.
	errUnconfirmed = failure.New(failure.Unknown, "CHATGPT_CONVERSATION_STATE_FAILED")

	// errDependencies refuses a capability without one of its ports.
	errDependencies = errors.New("the saved conversation capability needs all its ports")
)

// Deps are a Capability's ports; all are required.
type Deps struct {
	// Previews holds the read-only lane without keeping its gate locked.
	Previews capabilityport.Previews
	Settings peerport.ConversationSettings
	// Gate guards the record and what is known of it together.
	Gate    owner.Gate
	Records repoport.SavedConversationStore
	// Shared is the one-shot operation whose conversation the record may miss.
	Shared capabilityport.Shared
	Clock  clientport.Clock
	Log    clientport.Log
}

// Capability owns the saved conversation of one profile for one run of the app.
type Capability struct {
	parts Deps
	// The gate guards the fields below.
	recovered bool
	// fixtureOrigin is what the start named; a save is held to it too.
	fixtureOrigin string
	saved         conversation.Saved
	// said records that a response carried the notice. Only a proven refusal
	// leaves the acknowledgment open for another attempt in this run.
	setAside     bool
	said         bool
	noticeClosed bool
}

func (c *Capability) known() conversation.Known {
	return conversation.Known{
		State:      c.saved.State(),
		Continuity: c.saved.Continuity(),
		Refusal:    c.saved.Refusal(false),
	}
}

// New is inert: it calls no port.
func New(parts Deps) (*Capability, error) {
	if parts.Previews == nil || parts.Settings == nil || parts.Gate == nil || parts.Records == nil || parts.Shared == nil || parts.Clock == nil || parts.Log == nil {
		return nil, errDependencies
	}
	return &Capability{parts: parts}, nil
}

var _ capabilityport.Saved = (*Capability)(nil)

// keep saves the record of one operation, unresolved for a nil address. The gate
// is held. After a save that did not succeed the profile knows nothing.
func (c *Capability) keep(ctx context.Context, operationID string, address *string) error {
	record, ok := conversation.NewProfileRecord(operationID, address, c.parts.Clock.Now(), c.fixtureOrigin)
	c.saved = conversation.Saved{}
	if !ok {
		return ErrUnavailable
	}
	switch c.parts.Records.SaveConversation(ctx, record) {
	case repoport.SavedConversationWritten:
		c.saved = conversation.Saved{
			Available: true,
			Record:    &record,
		}
		return nil
	case repoport.SavedConversationRefused:
		return ErrUnavailable
	}
	return errUnconfirmed
}
