//go:build darwin || linux

package disk

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/progress"
)

// asideName is the private directory in the desktop's state directory that keeps
// the stage files a dead writer left. It lies outside the profile: the previous
// release inspects the Computer root, the journal and the profile by their exact
// names, and lists nothing beside them. No reader lists it.
const asideName = "computer-leftovers"

// earlierAside is where builds that no release carried kept these files, inside
// the Computer root. Only a Dev profile can hold it.
const earlierAside = "mutations-leftovers"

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

// Leftovers lists the stage files of a journal that holds only private records
// and recognizable stage files. Any other name or shape, and any doubt, gives
// none, so that nothing is moved. named is true only for a complete listing of
// record names and nothing else.
func (d *Disk) Leftovers(ctx context.Context) (found []leftover, named bool) {
	listed, ok := entryNames(ctx, d.dir)
	if !ok {
		return nil, false
	}
	var records, stages []string
	for _, name := range listed {
		switch {
		case validKey(name):
			records = append(records, name)
		case stagedKey(name) != "":
			stages = append(stages, name)
		default:
			return nil, false
		}
	}
	if len(stages) == 0 {
		return nil, d.Check() == nil
	}
	found = make([]leftover, 0, len(stages))
	// linked is the inode a record shares with its own stage file.
	linked := make(map[string]uint64, len(stages))
	for _, name := range stages {
		s, ok := d.stageFile(d.dir, name)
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
		found = append(found, leftover{
			name:  name,
			found: s,
		})
	}
	for _, key := range records {
		var s unix.Stat_t
		if ctx.Err() != nil || unix.Fstatat(d.dir, key, &s, unix.AT_SYMLINK_NOFOLLOW) != nil ||
			uint32(s.Mode)&unix.S_IFMT != unix.S_IFREG || uint32(s.Mode)&07777 != 0600 || s.Uid != d.root.OwnerUID || s.Size < 1 || s.Size > document.MaxRecordBytes {
			return nil, false
		}
		progress.Add(ctx, 1)
		if inode, two := linked[key]; s.Nlink != 1 && (!two || s.Nlink != 2 || inode != uint64(s.Ino)) {
			return nil, false
		}
	}
	return found, false
}

// entryNames lists a held directory, false where the listing is not complete.
func entryNames(ctx context.Context, dir int) ([]string, bool) {
	fd, err := unix.Openat(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	directory := os.NewFile(uintptr(fd), "mutation-leftovers")
	defer directory.Close()
	var listed []string
	for {
		names, err := directory.Readdirnames(256)
		listed = append(listed, names...)
		progress.Add(ctx, len(names))
		if errors.Is(err, io.EOF) {
			return listed, true
		}
		if err != nil || len(names) == 0 || ctx.Err() != nil {
			return nil, false
		}
	}
}

// AdoptEarlierAside moves the stage files of the earlier directory to where they
// are kept now and removes it. It takes only what setting aside could have put
// there, a private directory of private stage files of one name each. Anything
// else stays for the inspections to refuse.
func (d *Disk) AdoptEarlierAside(ctx context.Context) (result error) {
	computer := d.pins[len(d.pins)-2].fd
	old, err := unix.Openat(computer, earlierAside, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	aside := -1
	defer func() {
		for _, fd := range []int{aside, old} {
			if fd >= 0 && unix.Close(fd) != nil && result == nil {
				result = fault.Unknown()
			}
		}
	}()
	s, err := descriptor.Stat(old)
	if err != nil || !descriptor.Private(s, unix.S_IFDIR, 0700, d.root.OwnerUID) {
		return nil
	}
	names, ok := entryNames(ctx, old)
	if !ok {
		return nil
	}
	for _, name := range names {
		found, ok := d.stageFile(old, name)
		if !ok || stagedKey(name) == "" || found.Nlink != 1 {
			return nil
		}
	}
	if len(names) > 0 {
		if aside, err = d.aside(); err != nil {
			return err
		}
		for _, name := range names {
			if descriptor.MoveNew(old, name, aside, name) != nil {
				return fault.Unknown()
			}
		}
		if unix.Fsync(aside) != nil || unix.Fsync(old) != nil {
			return fault.Unknown()
		}
	}
	if d.Check() != nil || unix.Unlinkat(computer, earlierAside, unix.AT_REMOVEDIR) != nil || unix.Fsync(computer) != nil {
		return fault.Unknown()
	}
	return nil
}

// stageFile opens one stage file without following links and requires the shape
// stage gives it: a private regular file of this user, no larger than a record,
// with one name, or two after a publication that did not finish.
func (d *Disk) stageFile(dir int, name string) (unix.Stat_t, bool) {
	var s, named unix.Stat_t
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return s, false
	}
	s, err = descriptor.Stat(fd)
	if unix.Close(fd) != nil || err != nil || unix.Fstatat(dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(s, named) {
		return s, false
	}
	return s, uint32(s.Mode)&unix.S_IFMT == unix.S_IFREG && uint32(s.Mode)&07777 == 0600 && s.Uid == d.root.OwnerUID &&
		s.Size <= document.MaxRecordBytes && (s.Nlink == 1 || s.Nlink == 2)
}

// aside opens the directory in the desktop's state directory, creating it on
// first use. The product lays a Computer root out at <state>/go-core/computer. A
// root anywhere else has no such place, and nothing is written above it.
func (d *Disk) aside() (int, error) {
	// The pins run from / through the state directory, the profile and the
	// Computer root to the journal.
	computer := len(d.pins) - 2
	if computer < 3 || d.pins[computer].name != "computer" || d.pins[computer-1].name != "go-core" ||
		!descriptor.Private(d.pins[computer-2].initial, unix.S_IFDIR, 0700, d.root.OwnerUID) {
		return -1, fault.Unavailable()
	}
	root := d.pins[computer-2].fd
	if err := unix.Mkdirat(root, asideName, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
		return -1, fault.Unknown()
	}
	fd, err := unix.Openat(root, asideName, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, fault.Unavailable()
	}
	s, err := descriptor.Stat(fd)
	// The state directory is synced also when the directory was there: the run
	// that made it may have ended before its own sync.
	if err != nil || !descriptor.Private(s, unix.S_IFDIR, 0700, d.root.OwnerUID) || s.Dev != d.pins[len(d.pins)-1].initial.Dev || unix.Fsync(root) != nil {
		_ = unix.Close(fd)
		return -1, fault.Unavailable()
	}
	return fd, nil
}

// SetAside takes each leftover out of the journal. A file of one name moves to
// the directory in the state directory. A second name of a published record is
// only removed: moving it would keep the record's second link, and the bytes
// stay where they were published. The directory is made for the first file that
// moves into it. Every step leaves a store the next start settles.
func (d *Disk) SetAside(found []leftover) (result error) {
	aside := -1
	defer func() {
		if aside >= 0 && unix.Close(aside) != nil && result == nil {
			result = fault.Unknown()
		}
	}()
	for _, l := range found {
		now, ok := d.stageFile(d.dir, l.name)
		if !ok || !descriptor.Same(now, l.found) || now.Nlink != l.found.Nlink || d.Check() != nil {
			return fault.Unavailable()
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
			err = descriptor.MoveNew(d.dir, l.name, aside, l.name)
		}
		if err != nil {
			return fault.Unknown()
		}
	}
	if aside >= 0 && unix.Fsync(aside) != nil || unix.Fsync(d.dir) != nil || d.Check() != nil {
		return fault.Unknown()
	}
	return nil
}
