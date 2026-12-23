// Package conversation keeps the one saved ChatGPT conversation of a profile in
// <state>/chatgpt-conversation/chatgpt-conversation.json. The names, bytes, mode and bounds are
// those of the TypeScript store (src/apps/desktop/chatgpt/conversations.ts), so
// either language reads what the other wrote;
// tests/fixtures/retained-conversation-records.json states them.
//
// Nothing opens this repository yet: the TypeScript store still owns the file.
package conversation

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
)

// ErrOptions refuses a state directory that is not absolute and clean.
var ErrOptions = errors.New("conversation: a clean absolute state directory is required")

// The record directory, below the state directory.
const folder = "chatgpt-conversation"

// Repository is the record directory of one profile. It holds no descriptor
// between calls, so it has nothing to close. One process writes the record.
type Repository struct {
	state  string
	user   int
	system system
}

var _ repo.SavedConversationStore = (*Repository)(nil)

// New takes the profile's state directory without touching it: the first call
// creates what is missing. That directory and everything above it is trusted and
// may be reached through a link; nothing below it is.
func New(state string) (*Repository, error) {
	if !filepath.IsAbs(state) || filepath.Clean(state) != state {
		return nil, ErrOptions
	}
	return &Repository{state: state, user: os.Geteuid(), system: native()}, nil
}
