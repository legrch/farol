// Package registry keeps the live tasks in live-tasks.json: the directory,
// modes, schema and bytes of the desktop's earlier TypeScript writer, so that a
// build of either side of the switch reads the other's file. It is the one
// writer of the file and locks the directory.
package registry

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"sync"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

const (
	fileName = "live-tasks.json"
	// maxBytes is what every reader of the file reads at most.
	maxBytes = 128 * 1024
	// A second owner is told so after a tenth of a second of short attempts, never
	// waited out. A lock that was just released can look taken for up to 35 ms
	// while its former holder is starting a child.
	attempts = 21
	pause    = 5 * time.Millisecond
)

var (
	// errDirectory refuses a directory that would depend on where the process
	// runs.
	errDirectory = errors.New("live task directory is not absolute")
	errClosed    = errors.New("live task ownership was given up")
)

// folder is the directory of the file, held open by its owner. An error of stat
// or read is fs.ErrNotExist or matches a sentinel of the repo port.
type folder interface {
	// lock takes the exclusive kernel lock of the open directory without waiting.
	lock() (busy bool, err error)
	// named refuses a directory that its path no longer names.
	named() error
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
	device   uint64
	inode    uint64
	size     int64
	modified int64
	private  bool
}

// Repo is the one file of one directory. Constructing it touches nothing;
// taking the ownership makes the directory.
type Repo struct {
	directory string
	open      func(directory string) (folder, error)
}

var _ repoport.Registry = (*Repo)(nil)

// folderName is the folder under the state directory that holds the file.
const folderName = "live-tasks"

// New takes the state directory; the file lives in its live-tasks folder.
func New(state string) (*Repo, error) {
	directory := filepath.Join(state, folderName)
	if !filepath.IsAbs(directory) {
		return nil, errDirectory
	}
	return &Repo{
		directory: directory,
		open:      openFolder,
	}, nil
}

// OwnRegistry opens the directory, making it if it is absent, and locks it. There is no
// lock file. The lock is held until Close or the end of the process.
// Own reports Busy even if closing the busy directory fails.
func (r *Repo) OwnRegistry(ctx context.Context) (*repoport.OwnRegistryResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	held, err := r.open(r.directory)
	if err != nil {
		return nil, err
	}
	for attempt := 1; ; attempt++ {
		busy, err := held.lock()
		if err == nil && !busy {
			return &repoport.OwnRegistryResult{
				Owned: &owned{held: held},
				Busy:  false,
			}, nil
		}
		if err != nil || attempt == attempts {
			err = errors.Join(err, held.close())
			if !busy {
				return nil, err
			}
			return &repoport.OwnRegistryResult{
				Owned: nil,
				Busy:  busy,
			}, err
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), held.close())
		case <-time.After(pause):
		}
	}
}

// owned is the file in the hands of its owner: the locked directory.
type owned struct {
	// one call at a time, so that a failed save can tell its own file apart and
	// Close waits for a running one.
	calls  sync.Mutex
	held   folder
	closed bool
}

var _ repoport.Owned = (*owned)(nil)

// usable is the directory, while it is owned and still the one its path names.
// calls is held.
func (o *owned) usable(ctx context.Context) error {
	switch {
	case o.closed:
		return errClosed
	case ctx.Err() != nil:
		return ctx.Err()
	}
	return o.held.named()
}

// FindRegistry reads the file and refuses all of it on any fault. It repairs nothing.
func (o *owned) FindRegistry(ctx context.Context) (*conversation.Stored, error) {
	o.calls.Lock()
	defer o.calls.Unlock()
	if err := o.usable(ctx); err != nil {
		return nil, errors.Join(repoport.ErrRegistryUnreadable, err)
	}
	record, found, err := o.load()
	if !found {
		return nil, err
	}
	return &record, err
}

func (o *owned) load() (conversation.Stored, bool, error) {
	var none conversation.Stored
	data, err := o.held.read(fileName)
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

func (o *owned) Close() error {
	o.calls.Lock()
	defer o.calls.Unlock()
	if o.closed {
		return nil
	}
	o.closed = true
	// Closing a directory that was only read and synced loses nothing.
	return o.held.close()
}
