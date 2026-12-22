// Package registry keeps the live tasks in live-tasks.json, the file that
// apps/desktop/task/store.ts writes: the same directory, modes, schema and
// bytes. Nothing opens it yet: the service that owns the live tasks moves to Go
// in a later change.
package registry

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"sync"

	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/domain/registry"
)

const (
	fileName = "live-tasks.json"
	// maxBytes is what every reader of the file reads at most.
	maxBytes = 128 * 1024
)

// ErrDirectory refuses a directory that would depend on where the process runs.
var ErrDirectory = errors.New("live task directory is not absolute")

// folder is the directory of the file, held open for one load or save. An error
// of stat or read is fs.ErrNotExist or matches a sentinel of the repo port.
type folder interface {
	// stat describes a name without following it.
	stat(name string) (entry, error)
	// read returns a private file of at most maxBytes.
	read(name string) ([]byte, error)
	// create makes a new private file and refuses a name that exists.
	create(name string) (file, error)
	rename(from, to string) error
	remove(name string) error
	sync() error
	close() error
}

// file is a temporary file being written.
type file interface {
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

// entry identifies the object behind a name and the last change of its content.
type entry struct {
	device, inode  uint64
	size, modified int64
	private        bool
}

// Repository is the one file of one directory. Constructing it touches nothing;
// the first load or save makes the directory.
type Repository struct {
	directory string
	open      func(directory string) (folder, error)
	// saves never overlap, so that a failed one can tell its own file apart.
	saves sync.Mutex
}

var _ repo.Registry = (*Repository)(nil)

// New takes the directory that holds the file.
func New(directory string) (*Repository, error) {
	if !filepath.IsAbs(directory) {
		return nil, ErrDirectory
	}
	return &Repository{directory: directory, open: openFolder}, nil
}

// Load reads the file and refuses all of it on any fault. It repairs nothing.
func (r *Repository) Load(ctx context.Context) (registry.Stored, bool, error) {
	var none registry.Stored
	if err := ctx.Err(); err != nil {
		return none, false, err
	}
	held, err := r.open(r.directory)
	if err != nil {
		return none, false, err
	}
	defer held.close()
	data, err := held.read(fileName)
	if errors.Is(err, fs.ErrNotExist) {
		return none, false, nil
	}
	if err != nil {
		return none, false, err
	}
	state, err := decode(data)
	if err != nil {
		return none, false, err
	}
	return state, true, nil
}
