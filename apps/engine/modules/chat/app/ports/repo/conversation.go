package repo

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// SavedConversationWrite is the closed answer to changing the saved
// conversation. Only SavedConversationWritten proves the change.
type SavedConversationWrite string

const (
	// SavedConversationWritten: the change is durable.
	SavedConversationWritten SavedConversationWrite = "written"
	// SavedConversationRefused: this call certainly changed nothing.
	SavedConversationRefused SavedConversationWrite = "refused"
	// SavedConversationUnproven: the record may or may not have changed.
	SavedConversationUnproven SavedConversationWrite = "unproven"
)

var (
	// ErrSavedConversationUnsafe: the record or its directory is not a private
	// object of this user.
	ErrSavedConversationUnsafe = errors.New("CHATGPT_CONVERSATION_STATE_UNSAFE")
	// ErrSavedConversationCorrupt: the file holds no record.
	ErrSavedConversationCorrupt = errors.New("CHATGPT_CONVERSATION_STATE_CORRUPT")
)

// SavedConversationStore keeps the one saved conversation of a profile.
type SavedConversationStore interface {
	// An empty profile has no saved conversation and no error. It never changes the
	// record.
	FindSavedConversation(context.Context) (*conversation.Record, error)
	// SetAside moves whatever is at the record's name to a name of its own
	// beside it, where no call reads it again; it never removes or replaces.
	// The name says that the owner was not told of it.
	SetAside(context.Context) SavedConversationWrite
	// Untold reports whether something set aside still has such a name.
	Untold(context.Context) (bool, error)
	// Told takes that away from the name, once the owner was told.
	Told(context.Context) SavedConversationWrite
	// Save replaces the record.
	Save(context.Context, conversation.Record) SavedConversationWrite
	// Clear removes the record; there being none is a written answer.
	Clear(context.Context) SavedConversationWrite
}
