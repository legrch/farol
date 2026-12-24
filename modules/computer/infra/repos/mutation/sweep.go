//go:build darwin || linux

package mutation

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// asideName is the private directory beside mutations/ that keeps the stage
// files a dead writer left. No journal reader lists it.
const asideName = "mutations-leftovers"

// stageMark is what stage puts between a record key and its random suffix.
const stageMark = ".tmp-"

// leftover is one stage file a dead writer left in the journal.
type leftover struct {
	name  string
	found unix.Stat_t
}

// stagedKey is the record key whose stage file the name is, "" for any other
// name: a dot, the key, the mark and the 16 lowercase hex digits stage draws.
func stagedKey(name string) string {
	key, suffix, marked := strings.Cut(strings.TrimPrefix(name, "."), stageMark)
	if !strings.HasPrefix(name, ".") || !marked || !validKey(key) || len(suffix) != 16 || strings.Trim(suffix, "0123456789abcdef") != "" {
		return ""
	}
	return key
}

// setAsideStages clears the journal of the stage files a killed writer left, so
// that a fresh start can read it. The caller holds the repository, and with it
// the writer lock: no write is under way, so every stage file is a dead one.
// Its bytes are never read, published or merged: the published record stays the
// only truth. What this cannot recognize it leaves for the inspection to
// refuse; an error means a move was refused or is not confirmed. named says that
// every name was listed and each is a record's, so that the inspection under the
// same lock does not list them again for their names.
func (r *Repository) setAsideStages(ctx context.Context) (named bool, err error) {
	d, ok := r.disk.(*disk)
	if !ok || r.ready(ctx) != nil {
		return false, nil
	}
	found, named := d.leftovers(ctx)
	if len(found) == 0 {
		return named, nil
	}
	return false, d.setAside(found)
}

// freshHistory sets the stage files aside and qualifies what is left, under one
// hold of the writer.
func (r *Repository) freshHistory(ctx context.Context, selection SettledSelection) (bool, error) {
	if r == nil || ctx == nil {
		return false, errors.Join(errProcessSafetyUnconfirmed, unavailable())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	named, err := r.setAsideStages(ctx)
	if err != nil {
		return false, errors.Join(errProcessSafetyUnconfirmed, settledRefusal(), err)
	}
	unknown, err := r.qualifyHistoryLocked(ctx, selection, named, nil)
	if err != nil {
		return false, errors.Join(errProcessSafetyUnconfirmed, err)
	}
	return unknown, nil
}

// leftovers lists the stage files of a journal that holds only private records
// and recognizable stage files. Any other name or shape, and any doubt, gives
// none, so that nothing is moved. named is true only for a complete listing of
// record names and nothing else.
func (d *disk) leftovers(ctx context.Context) (found []leftover, named bool) {
	fd, err := unix.Openat(d.dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	directory := os.NewFile(uintptr(fd), "mutation-leftovers")
	defer directory.Close()
	var records, stages []string
	for {
		names, err := directory.Readdirnames(256)
		for _, name := range names {
			switch {
			case validKey(name):
				records = append(records, name)
			case stagedKey(name) != "":
				stages = append(stages, name)
			default:
				return nil, false
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || len(names) == 0 || ctx.Err() != nil {
			return nil, false
		}
	}
	if len(stages) == 0 {
		return nil, d.check() == nil
	}
	found = make([]leftover, 0, len(stages))
	// linked is the inode a record shares with its own stage file.
	linked := make(map[string]uint64, len(stages))
	for _, name := range stages {
		s, ok := d.stageFile(name)
		if !ok {
			return nil, false
		}
		if s.Nlink == 2 {
			key := stagedKey(name)
			var record unix.Stat_t
			if unix.Fstatat(d.dir, key, &record, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(record, s) {
				return nil, false
			}
			linked[key] = uint64(s.Ino)
		}
		found = append(found, leftover{name: name, found: s})
	}
	for _, key := range records {
		var s unix.Stat_t
		if ctx.Err() != nil || unix.Fstatat(d.dir, key, &s, unix.AT_SYMLINK_NOFOLLOW) != nil ||
			uint32(s.Mode)&unix.S_IFMT != unix.S_IFREG || uint32(s.Mode)&07777 != 0600 || s.Uid != d.root.OwnerUID || s.Size < 1 || s.Size > maxRecordBytes {
			return nil, false
		}
		if inode, two := linked[key]; s.Nlink != 1 && (!two || s.Nlink != 2 || inode != uint64(s.Ino)) {
			return nil, false
		}
	}
	return found, false
}

// stageFile opens one stage file without following links and requires the shape
// stage gives it: a private regular file of this user, no larger than a record,
// with one name, or two after a publication that did not finish.
func (d *disk) stageFile(name string) (unix.Stat_t, bool) {
	var s, named unix.Stat_t
	fd, err := unix.Openat(d.dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return s, false
	}
	s, err = descriptor.Stat(fd)
	if unix.Close(fd) != nil || err != nil || unix.Fstatat(d.dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(s, named) {
		return s, false
	}
	return s, uint32(s.Mode)&unix.S_IFMT == unix.S_IFREG && uint32(s.Mode)&07777 == 0600 && s.Uid == d.root.OwnerUID &&
		s.Size <= maxRecordBytes && (s.Nlink == 1 || s.Nlink == 2)
}

// aside opens the directory beside the journal, creating it on first use.
func (d *disk) aside() (int, error) {
	root := d.pins[len(d.pins)-2].fd
	if err := unix.Mkdirat(root, asideName, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
		return -1, unknown()
	}
	fd, err := unix.Openat(root, asideName, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, unavailable()
	}
	s, err := descriptor.Stat(fd)
	// The root is synced also when the directory was there: the run that made it
	// may have ended before its own sync.
	if err != nil || !descriptor.Private(s, unix.S_IFDIR, 0700, d.root.OwnerUID) || s.Dev != d.pins[len(d.pins)-1].initial.Dev || unix.Fsync(root) != nil {
		_ = unix.Close(fd)
		return -1, unavailable()
	}
	return fd, nil
}

// setAside takes each leftover out of the journal. A file of one name moves to
// the directory beside the journal. A second name of a published record is only
// removed: moving it would keep the record's second link, and the bytes stay
// where they were published. The directory is made for the first file that moves
// into it. Every step leaves a store the next start settles.
func (d *disk) setAside(found []leftover) (result error) {
	aside := -1
	defer func() {
		if aside >= 0 && unix.Close(aside) != nil && result == nil {
			result = unknown()
		}
	}()
	for _, l := range found {
		now, ok := d.stageFile(l.name)
		if !ok || !descriptor.Same(now, l.found) || now.Nlink != l.found.Nlink || d.check() != nil {
			return unavailable()
		}
		var err error
		if now.Nlink == 2 {
			err = unix.Unlinkat(d.dir, l.name, 0)
		} else {
			if aside < 0 {
				if aside, err = d.aside(); err != nil {
					return err
				}
			}
			err = moveAside(d.dir, l.name, aside)
		}
		if err != nil {
			return unknown()
		}
	}
	if aside >= 0 && unix.Fsync(aside) != nil || unix.Fsync(d.dir) != nil || d.check() != nil {
		return unknown()
	}
	return nil
}
