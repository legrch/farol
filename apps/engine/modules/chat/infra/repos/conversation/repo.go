// Package conversation keeps the one saved ChatGPT conversation of a profile in
// <state>/chatgpt-conversation/chatgpt-conversation.json. The names, bytes, mode and bounds are
// those of the TypeScript store this replaced, so an old profile opens and a
// revert reads what this wrote; tests/fixtures/retained-conversation-records.json
// states them as that store wrote and read them.
package conversation

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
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
	// proven is set once the record directory's name in the state directory is
	// known to last.
	proven atomic.Bool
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
