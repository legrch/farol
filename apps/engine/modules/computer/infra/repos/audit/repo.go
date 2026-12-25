//go:build darwin || linux

// Package audit keeps the operations log on disk: the segments of newline
// terminated entries, their index files, each writer's diagnostics and the
// owner's workspace labels. Names, bytes, modes and limits are those of the
// files already there.
package audit

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/pkg/limit"
)

const (
	labelsFile  = "workspace-labels.json"
	labelsBytes = 65536
)

// Repository is one writer of the operations directory. Other processes may
// write their own segments beside it.
type Repository struct {
	directory string
	limits    audit.Limits
	now       func() time.Time
	// write is the one place bytes reach a file.
	write func(*os.File, []byte) error
	// load is the one place retention reads a segment.
	load func(*os.File, int64) ([]byte, error)
	// openFile is the one place a file of the log is opened, and sync the one
	// place it waits for the disk.
	openFile func(string, int, os.FileMode) (*os.File, error)
	sync     func(*os.File) error

	mu          sync.Mutex
	writer      string
	segment     string
	segmentTime int64
	segmentDay  int64
	indexes     map[string]indexed
	reads       map[string]segmentRead
}

var _ repo.Audit = (*Repository)(nil)

// New opens nothing: the directory is made by the first write.
func New(directory string, limits audit.Limits, now func() time.Time) *Repository {
	r := &Repository{directory: directory, limits: limits, now: now, indexes: map[string]indexed{}, reads: map[string]segmentRead{},
		load: content, openFile: os.OpenFile, sync: (*os.File).Sync,
		write: func(file *os.File, data []byte) error {
			_, err := file.Write(data)
			return err
		}}
	r.writer = r.name(now().UnixMilli())
	return r
}

func (r *Repository) name(at int64) string {
	return fmt.Sprintf("%013s-%s", strconv.FormatInt(at, 10), r.NewID())
}

// NewID is a fresh version 4 UUID.
func (r *Repository) NewID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Writer is the name of this writer's own diagnostics.
func (r *Repository) Writer() string { return r.writer }

// Append stores the lines of entries in order. A segment holds one day's
// entries, up to its size.
func (r *Repository) Append(entries []audit.Entry) (err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(entries) == 0 {
		return nil
	}
	if err := r.prepare(); err != nil {
		return err
	}
	var file *os.File
	var size int64
	// The segment's index while this batch extends it, so that the pass that
	// follows does not read the segment again for what was just written.
	var extended *indexed
	var expected int64
	settle := func() error {
		if file == nil {
			return nil
		}
		current := file
		file = nil
		err := r.sync(current)
		if extended != nil {
			// Anything else that reached the file is told by its size.
			if info, stated := current.Stat(); err == nil && stated == nil && info.Size() == expected {
				extended.stamp = stampOf(info)
				r.indexes[filepath.Base(current.Name())] = *extended
			}
			extended = nil
		}
		return errors.Join(err, current.Close())
	}
	defer func() { err = errors.Join(err, settle()) }()
	for _, entry := range entries {
		day := entry.At / audit.Day.Milliseconds()
		if r.segment != "" && day != r.segmentDay {
			if err := settle(); err != nil {
				return err
			}
			r.segment = ""
		}
		if file == nil {
			var before fs.FileInfo
			if file, size, before, err = r.openSegment(day); err != nil {
				return err
			}
			if known, ok := r.indexes[r.segment]; ok && known.stamp == stampOf(before) {
				extended, expected = &known, size
			}
			delete(r.indexes, r.segment)
		}
		line := audit.Line(entry)
		if err := r.write(file, line); err != nil {
			extended = nil
			return err
		}
		if extended != nil {
			extended.add(line)
			expected += int64(len(line))
		}
		if size += int64(len(line)); size >= r.limits.SegmentBytes {
			if err := settle(); err != nil {
				return err
			}
			r.segment = ""
		}
	}
	return nil
}

// openSegment opens the current segment for appending, beginning a new one where
// there is none or where something else grew it to its size: what is added past
// that could never be read. A record torn by an earlier failure is closed with a
// newline, so that it does not take the next one with it.
func (r *Repository) openSegment(day int64) (*os.File, int64, fs.FileInfo, error) {
	if r.segment == "" {
		r.segmentTime = max(r.now().UnixMilli(), r.segmentTime+1)
		r.segment, r.segmentDay = r.name(r.segmentTime)+".jsonl", day
	}
	file, info, err := r.open(r.segment, os.O_RDWR|os.O_APPEND|os.O_CREATE)
	if err != nil {
		return nil, 0, nil, err
	}
	size := info.Size()
	if size > 0 && size >= r.limits.SegmentBytes {
		if err := file.Close(); err != nil {
			return nil, 0, nil, err
		}
		r.segment = ""
		return r.openSegment(day)
	}
	if size > 0 {
		var last [1]byte
		if _, err := file.ReadAt(last[:], size-1); err != nil {
			return nil, 0, nil, errors.Join(err, file.Close())
		}
		if last[0] != '\n' {
			if err := r.write(file, []byte{'\n'}); err != nil {
				return nil, 0, nil, errors.Join(err, file.Close())
			}
			size++
		}
	}
	return file, size, info, nil
}

// Labels reads the owner's workspace index. A missing or unreadable one labels
// nothing, and one damaged label grants nothing to the others.
func (r *Repository) Labels() []audit.Label {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.validate() != nil {
		return nil
	}
	file, info, err := r.open(labelsFile, os.O_RDONLY)
	if err != nil {
		return nil
	}
	defer file.Close()
	if info.Size() > labelsBytes {
		return nil
	}
	data, err := limit.Read(file, labelsBytes)
	if err != nil {
		return nil
	}
	return decodeLabels(data)
}

// SaveLabels replaces the owner's workspace index.
func (r *Repository) SaveLabels(labels []audit.Label) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.prepare(); err != nil {
		return err
	}
	return r.replace(labelsFile, encodeLabels(labels))
}

// SaveCounters replaces one writer's diagnostics file.
func (r *Repository) SaveCounters(writer string, counters audit.Counters) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !audit.Writer(writer) {
		return errFile
	}
	if err := r.prepare(); err != nil {
		return err
	}
	if counters.RecentRejections == nil {
		counters.RecentRejections = []audit.Rejection{}
	}
	return r.replace(writer+".diagnostics.json", audit.Marshal(counters))
}

// entries names the files of the directory in order.
func (r *Repository) entries() ([]string, error) {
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
