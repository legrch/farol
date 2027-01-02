//go:build darwin || linux

// Package audit keeps the operations log on disk: the segments of newline
// terminated entries, their index files, each writer's diagnostics and the
// owner's workspace labels. Names, bytes, modes and limits are those of the
// files already there.
package audit

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/pkg/id"
)

const (
	labelsFile  = "workspace-labels.json"
	labelsBytes = 65536
)

// Repo is one writer of the operations directory. Other processes may
// write their own segments beside it.
type Repo struct {
	directory string
	limits    audit.Limits
	now       func() time.Time
	// write is the one place bytes reach a file.
	write func(*os.File, []byte) error
	// load is the one place retention reads a segment.
	load func(*os.File, int64) ([]byte, error)
	// openFile is the one place a file of the log is opened, and sync the one
	// place it waits for the disk, of a file or of the directory.
	openFile func(string, int, os.FileMode) (*os.File, error)
	sync     func(*os.File) error

	mu sync.Mutex
	// rooted says that this writer has made the name of the directory durable.
	rooted      bool
	writer      string
	segment     string
	segmentTime int64
	segmentDay  int64
	indexes     map[string]indexed
	reads       map[string]segmentRead
}

var _ repoport.Audit = (*Repo)(nil)

// New opens nothing: the directory is made by the first write.
func New(directory string, limits audit.Limits, now func() time.Time) *Repo {
	r := &Repo{
		directory: directory,
		limits:    limits,
		now:       now,
		indexes:   map[string]indexed{},
		reads:     map[string]segmentRead{},
		load:      content,
		openFile:  os.OpenFile,
		sync:      (*os.File).Sync,
		write: func(file *os.File, data []byte) error {
			_, err := file.Write(data)
			return err
		},
	}
	r.writer = r.name(now().UnixMilli())
	return r
}

func (r *Repo) name(at int64) string {
	return fmt.Sprintf("%013s-%s", strconv.FormatInt(at, 10), r.NewID())
}

// NewID is a fresh version 4 UUID.
func (r *Repo) NewID() string {
	// Reading randomness never fails: the process dies where there is none.
	made, _ := id.Random{}.New()
	return made
}

// WriterName is the name of this writer's own diagnostics.
func (r *Repo) WriterName() string { return r.writer }

// entries names the files of the directory in order.
func (r *Repo) entries() ([]string, error) {
	found, err := os.ReadDir(r.directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	names := make([]string, 0, len(found))
	for _, each := range found {
		names = append(names, each.Name())
	}
	slices.Sort(names)
	return names, err
}

// content reads a whole file the directory lists, which is at most a segment
// with its slack.
func content(file *os.File, size int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(file, size+audit.Slack))
}

// SaveCounters replaces one writer's diagnostics file.
func (r *Repo) SaveCounters(p repoport.SaveCountersParams) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !audit.Writer(p.Writer) {
		return errFile
	}
	if err := r.prepare(); err != nil {
		return err
	}
	if p.Counters.RecentRejections == nil {
		p.Counters.RecentRejections = []audit.Rejection{}
	}
	return r.replace(p.Writer+".diagnostics.json", fields.Marshal(audit.Saved(p.Counters)))
}
