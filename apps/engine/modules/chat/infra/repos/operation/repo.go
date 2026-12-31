// Package operation keeps the ledger of one-shot ChatGPT operations in the files
// that every build so far has written: the same directories, names, modes, checks
// and bytes; tests/fixtures/chatgpt-task-journal.json states them.
// The files hold phases and counts only, never prompt or answer text.
//
// Save and Persist answer done only after syncing, besides the journal's own
// directory, the directories that hold the entries this ledger or the lease may
// have made: the state directory, for the journal's, and its parent, the
// profile, for the state directory's. Every call does, whoever made them. The
// profile and everything above it are taken as durable.
package operation

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

const (
	sharedDirectory = "chatgpt-task-journal"
	sharedFile      = "chatgpt-task-journal.json"
)

// ErrDirectory refuses a state directory that would depend on where the process
// runs, or that a trailing slash would follow as a link.
var ErrDirectory = errors.New("operation ledger directory is not a clean absolute path")

// folder is one directory of the ledger, held open for one call. An error of
// stat or read is fs.ErrNotExist or matches a sentinel of the repo port.
type folder interface {
	// named refuses a directory that its path no longer names.
	named() error
	// stat describes a name without following it.
	stat(name string) (entry, error)
	// read returns a private file of at most operation.RecordBytes.
	read(name string) ([]byte, error)
	// create makes a new private file and refuses a name that exists.
	create(name string) (file, error)
	rename(from, to string) error
	remove(name string) error
	// flush makes the content of a private file durable.
	flush(name string) error
	sync() error
	close() error
}

// file is a temporary file being written.
type file interface {
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

// entry identifies the object behind a name and the last change of it.
type entry struct {
	device, inode     uint64
	mode, user, group uint32
	changed           int64
	size              int64
	private           bool
}

// Repository is the ledger of one state directory. It holds nothing between
// calls, so it has nothing to close; constructing it touches nothing.
type Repository struct {
	state string
	open  func(directory string) (folder, error)
	// settle makes the entries of a directory durable.
	settle func(directory string) error
}

var _ repo.Operations = (*Repository)(nil)

// New takes the state directory of the profile.
func New(state string) (*Repository, error) {
	if !filepath.IsAbs(state) || filepath.Clean(state) != state {
		return nil, ErrDirectory
	}
	return &Repository{state: state, open: openFolder, settle: syncDirectory}, nil
}

// directory is where the journal is.
func (r *Repository) directory() string {
	return filepath.Join(r.state, sharedDirectory)
}

// hold opens the directory of the journal.
func (r *Repository) hold(ctx context.Context) (folder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return r.open(r.directory())
}

// link makes durable the entries that lead to the directory of the journal.
func (r *Repository) link() error {
	if err := r.settle(r.state); err != nil {
		return err
	}
	return r.settle(filepath.Dir(r.state))
}

func syncDirectory(directory string) error {
	opened, err := os.Open(directory)
	if err != nil {
		return err
	}
	return errors.Join(opened.Sync(), opened.Close())
}

// Load reads the file, making its directory, and refuses all of it on any fault.
// It repairs no content.
func (r *Repository) Load(ctx context.Context) (operation.Record, bool, error) {
	var none operation.Record
	held, err := r.hold(ctx)
	if err != nil {
		return none, false, unreadable(err)
	}
	defer held.close()
	data, err := held.read(sharedFile)
	if errors.Is(err, fs.ErrNotExist) {
		return none, false, nil
	}
	if err != nil {
		return none, false, unreadable(err)
	}
	record, err := decode(data)
	if err != nil {
		return none, false, err
	}
	return record, true, nil
}

// Persist syncs the file, the directories that lead to it and its own, which its
// path must still name afterwards. Anything else leaves its durability unknown.
func (r *Repository) Persist(ctx context.Context) error {
	held, err := r.hold(ctx)
	if err != nil {
		return unknown(err)
	}
	defer held.close()
	if err := errors.Join(held.flush(sharedFile), r.link()); err != nil {
		return unknown(err)
	}
	if err := errors.Join(held.sync(), held.named()); err != nil {
		return unknown(err)
	}
	return nil
}

// unreadable names a failed read, unless it already says why.
func unreadable(cause error) error {
	if errors.Is(cause, repo.ErrOperationUnsafe) || errors.Is(cause, repo.ErrOperationCorrupt) ||
		errors.Is(cause, repo.ErrOperationUnreadable) {
		return cause
	}
	return errors.Join(repo.ErrOperationUnreadable, cause)
}

func unsaved(cause error) error {
	return errors.Join(repo.ErrOperationUnsaved, cause)
}

func unknown(cause error) error {
	return errors.Join(repo.ErrOperationUnknown, cause)
}
