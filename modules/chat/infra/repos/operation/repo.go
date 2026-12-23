// Package operation keeps the ledger of one-shot ChatGPT operations in the files
// that src/apps/desktop/chatgpt/journal.ts writes: the same directories, names,
// modes, checks and bytes; tests/fixtures/chatgpt-task-journal.json states them.
// The files hold phases and counts only, never prompt or answer text.
//
// Save and Persist answer done only after syncing, besides the journal's own
// directory, the directories that hold the entries this ledger or the lease may
// have made: the state directory, for the shared journal's, and its parent, the
// profile, for the state directory's. Every call does, whoever made them. The
// profile and everything above it are taken as durable.
//
// Nothing opens this repository yet: the TypeScript journal still writes every
// operation of the product.
package operation

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/domain/operation"
)

const (
	sharedDirectory = "chatgpt-task-journal"
	sharedFile      = "chatgpt-task-journal.json"
	attemptPrefix   = "deep-test-"
	attemptSuffix   = ".json"
)

var (
	// ErrDirectory refuses a state directory that would depend on where the
	// process runs, or that a trailing slash would follow as a link.
	ErrDirectory = errors.New("operation ledger directory is not a clean absolute path")
	errJournal   = errors.New("operation journal cannot be named")
)

// access is what opening a directory may do to it.
type access uint8

const (
	// repaired: it is made if absent, and the access of others is taken back.
	repaired access = iota
	// strict: it is made if absent, and refused while others can reach it.
	strict
	// listed: it must exist and be private; an absent one is fs.ErrNotExist.
	listed
)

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
	// names lists the directory, once.
	names() ([]string, error)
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
	open  func(directory string, how access) (folder, error)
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

// place is where a journal is. The shared one has its own directory, which is
// repaired; an attempt lies in the state directory itself, which is not.
func (r *Repository) place(journal operation.Journal) (directory, name string, how access, err error) {
	switch {
	case !journal.Valid():
		return "", "", 0, errJournal
	case journal.Deep():
		return r.state, attemptPrefix + journal.Attempt + attemptSuffix, strict, nil
	}
	return filepath.Join(r.state, sharedDirectory), sharedFile, repaired, nil
}

// hold opens the directory of a journal.
func (r *Repository) hold(ctx context.Context, journal operation.Journal) (folder, string, error) {
	directory, name, how, err := r.place(journal)
	if err != nil {
		return nil, "", err
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	held, err := r.open(directory, how)
	return held, name, err
}

// link makes durable the entries that lead to the directory of a journal.
func (r *Repository) link(journal operation.Journal) error {
	if !journal.Deep() {
		if err := r.settle(r.state); err != nil {
			return err
		}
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
func (r *Repository) Load(ctx context.Context, journal operation.Journal) (operation.Record, bool, error) {
	var none operation.Record
	held, name, err := r.hold(ctx, journal)
	if err != nil {
		return none, false, unreadable(err)
	}
	defer held.close()
	data, err := held.read(name)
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
	if !journal.Holds(record.ID, record.Kind) {
		return none, false, repo.ErrOperationCorrupt
	}
	return record, true, nil
}

// Persist syncs the file, the directories that lead to it and its own, which its
// path must still name afterwards. Anything else leaves its durability unknown.
func (r *Repository) Persist(ctx context.Context, journal operation.Journal) error {
	held, name, err := r.hold(ctx, journal)
	if err != nil {
		return unknown(err)
	}
	defer held.close()
	if err := errors.Join(held.flush(name), r.link(journal)); err != nil {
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

func unsaved(cause error) error { return errors.Join(repo.ErrOperationUnsaved, cause) }

func unknown(cause error) error { return errors.Join(repo.ErrOperationUnknown, cause) }
