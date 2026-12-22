// Package admission keeps the durable records of admitted Route B turns, one
// file per turn key in <state>/provider-turns. The names, bytes and modes are
// those of the TypeScript provider (apps/desktop/provider/journal.ts), so a
// provider of either language reads every record the other one wrote;
// tests/fixtures/provider-turn-records.json states them. Records hold digests
// only, never request text.
//
// Nothing opens this repository yet: the TypeScript provider still admits every
// Route B turn.
package admission

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
)

// ErrOptions refuses a repository without a clock or without a clean absolute
// directory. A trailing slash is not clean: it would follow a symbolic link.
var ErrOptions = errors.New("admission: a clean absolute directory and a clock are required")

// Clock tells the time that the retention of records is measured against.
type Clock interface{ Now() time.Time }

// Repository is the record directory of one profile. It holds no descriptor
// between calls, so it has nothing to close.
type Repository struct {
	root   string
	clock  Clock
	user   int
	system system
	swept  sync.Once
}

var _ repo.TurnAdmissionStore = (*Repository)(nil)

// New names the record directory, without touching it: the first admission
// creates it.
func New(root string, clock Clock) (*Repository, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || clock == nil {
		return nil, ErrOptions
	}
	return &Repository{root: root, clock: clock, user: os.Geteuid(), system: native()}, nil
}
