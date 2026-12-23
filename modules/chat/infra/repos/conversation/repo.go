// Package conversation keeps the one saved ChatGPT conversation of a profile in
// <directory>/chatgpt-conversation.json. The name, bytes, mode and bounds are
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

// ErrOptions refuses a directory that is not absolute and clean.
var ErrOptions = errors.New("conversation: a clean absolute directory is required")

// Repository is the record directory of one profile. It holds no descriptor
// between calls, so it has nothing to close. One process writes the record.
type Repository struct {
	root   string
	user   int
	system system
}

var _ repo.SavedConversationStore = (*Repository)(nil)

// New names the record directory without touching it: the first call creates it.
func New(root string) (*Repository, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return nil, ErrOptions
	}
	return &Repository{root: root, user: os.Geteuid(), system: native()}, nil
}
