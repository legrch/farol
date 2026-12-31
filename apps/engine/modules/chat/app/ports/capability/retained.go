package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// Saved is the saved conversation of a profile. A change has three answers: a
// result is durable, a failure of kind failure.Refused wrote nothing and one of
// kind failure.Unknown may have written.
type Saved interface {
	// Recover reads the record, once for this run. fixtureOrigin names the
	// loopback page of an end-to-end test, empty for none.
	Recover(ctx context.Context, fixtureOrigin string) (*SavedRecovery, error)
	// Remove is the owner's reset.
	Remove(ctx context.Context) (*SavedRemoval, error)
	// Retain keeps what a finished task leaves of its conversation.
	Retain(ctx context.Context, id string, outcome conversation.Outcome, page conversation.Shown) (conversation.Known, error)
}

// Retainer is the saved conversation as a finished task leaves it.
type Retainer interface {
	Retain(ctx context.Context, id string, outcome conversation.Outcome, page conversation.Shown) (conversation.Known, error)
}

// SavedRecovery is what the start shows. Address is the retained address it
// opens, empty for the home page. SetAside says that a record that could never
// be used was set aside and the owner was not yet told.
type SavedRecovery struct {
	conversation.Known
	Address  string
	SetAside bool
}

// SavedRemoval is the conversation after the record is gone. Dismissed names the
// shared operation the removal gave up, or none.
type SavedRemoval struct {
	conversation.Known
	Dismissed string
}
