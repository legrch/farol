//go:build darwin || linux

package profile

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"

	"golang.org/x/sys/unix"
)

// The engine's lock of its Access Store, and a first store it had not yet given
// its name.
const (
	accessLock        = "computer-access.lock"
	accessUnpublished = ".computer-access-first.tmp"
)

// The marker before it has its name.
var markerUnpublished = regexp.MustCompile(`^\.profile-[A-Za-z0-9-]{1,36}\.tmp$`)

// NewID is a new random UUID, the form of a new profile and Computer.
func NewID() string {
	var b [16]byte
	// Read never fails: the process dies where there is no randomness.
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// ValidNewID says whether an ID may name a new Computer: a version 4 UUID, as
// the settings document demands. An ID already recorded is not judged by it.
func ValidNewID(id string) bool { return uuid.MatchString(id) }

// names are the names in a directory, none where there is no directory. A link
// or anything else in its place is refused.
func names(parent int, name string) ([]string, error) {
	fd, err := unix.Openat(parent, name, OpenFlags, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	return file.Readdirnames(-1)
}

// neverServed judges from what is on disk whether no engine ever served this
// profile. The engine publishes its Access Store (computer/computer-access.json)
// before it keeps anything else here, and removes nothing it kept. So a profile
// without one, holding no more than what is made on the way to it, reads as
// never served. Every other name, known or not, is a former life: then a missing
// store stays missing and is refused.
//
// A served profile stripped back to exactly this cannot be told from it, unless
// its lock holds a transition mark (ownSkeleton): nothing beside go-core helps,
// as releases before the engine wrote the settings document and the launch
// root's lock. Its new store holds nothing. What is served from then on is what
// the settings document says, and what only the lost files restricted is gone
// with them.
func neverServed(root int) (bool, error) {
	for _, holder := range []struct {
		name    string
		allowed []string
	}{
		{".", []string{"chat", "computer", markerName, "task"}},
		{"chat", nil},
		{"task", nil},
		{"computer", []string{"mutations", accessLock, accessUnpublished}},
		{"computer/mutations", nil},
	} {
		found, err := names(root, holder.name)
		if err != nil {
			return false, err
		}
		for _, name := range found {
			if !slices.Contains(holder.allowed, name) && !(holder.name == "." && markerUnpublished.MatchString(name)) {
				return false, nil
			}
		}
	}
	return true, nil
}

// ownSkeleton refuses unless everything such a profile holds is this user's own
// and private. A link, or an entry of another mode or owner, is neither repaired
// nor written through. The engine's lock is empty until a served profile marks
// its first transition in it: one that holds anything tells of a former life.
func ownSkeleton(root int) error {
	for _, holder := range []string{".", "chat", "computer", "computer/mutations", "task"} {
		found, err := names(root, holder)
		if err != nil {
			return err
		}
		for _, name := range found {
			var stat unix.Stat_t
			err := unix.Fstatat(root, holder+"/"+name, &stat, unix.AT_SYMLINK_NOFOLLOW)
			// Another provisioner named the profile and took its unnamed file.
			if errors.Is(err, unix.ENOENT) && markerUnpublished.MatchString(name) {
				continue
			}
			if err != nil {
				return err
			}
			switch name {
			case "chat", "computer", "mutations", "task":
				if !private(stat) {
					return Fail(Storage)
				}
			default:
				if uint32(stat.Mode)&unix.S_IFMT != unix.S_IFREG || stat.Uid != (Native{}).Uid() || uint32(stat.Mode)&0777 != 0600 || name == accessLock && stat.Size != 0 {
					return Fail(Storage)
				}
			}
		}
	}
	return nil
}

// makeDirectory makes a private directory, or keeps what has its name already,
// which the caller then judges.
func makeDirectory(parent int, name string) (bool, error) {
	err := unix.Mkdirat(parent, name, 0700)
	if errors.Is(err, unix.EEXIST) {
		return false, nil
	}
	return err == nil, err
}

// provision makes what a profile no engine has served still lacks: its
// directories and its marker, durable before the engine is started over them.
func (o opener) provision(parent, root pinned, computerID string) error {
	if err := ownSkeleton(root.fd); err != nil {
		return err
	}
	var computer pinned
	for _, name := range []string{"computer", "computer/mutations", "chat", "task"} {
		if _, err := makeDirectory(root.fd, name); err != nil {
			return err
		}
		if err := o.at(name); err != nil {
			return err
		}
		physical, err := Native{}.PhysicalPath(root.fd)
		if err != nil {
			return err
		}
		child, err := pin(root.fd, name, physical+"/"+name)
		if err != nil {
			return err
		}
		if name == "computer" {
			computer = child
			defer computer.close()
		} else {
			child.close()
		}
	}
	if err := o.publish(root.fd, computerID); err != nil {
		return err
	}
	for _, held := range []pinned{computer, root, parent} {
		if err := errors.Join(unix.Fsync(held.fd), held.unchanged()); err != nil {
			return err
		}
	}
	return nil
}

// marking is the marker as it stands: absent, cut short so that it says nothing,
// as an interrupted first run of an earlier release left it, or written. A
// written one is for the full check. A cut one is named by its file, to be told
// from any other.
type marking struct {
	written, cut  bool
	device, inode uint64
}

func (o opener) marked(root int) (marking, error) {
	fd, err := o.openMarker(root)
	if errors.Is(err, unix.ENOENT) {
		return marking{}, nil
	}
	if err != nil {
		return marking{}, err
	}
	defer unix.Close(fd)
	raw, stat, _, err := o.settled(fd)
	if err != nil {
		return marking{}, err
	}
	if json.Valid(raw) {
		return marking{written: true}, nil
	}
	return marking{cut: true, device: uint64(stat.Dev), inode: stat.Ino}, nil
}

// removeCut removes a cut marker only while it is still the file that was judged
// and still says nothing: one that another provisioner made whole stays. The look
// and the removal are one step under a lock of the directory: until a cut marker
// is removed nothing can take its name, so no other engine's marker is lost. A
// provisioner that finds the lock taken is refused and opens at its next start.
func (o opener) removeCut(root int, judged marking) (err error) {
	if unix.Flock(root, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return Fail(Storage)
	}
	defer func() { err = errors.Join(err, unix.Flock(root, unix.LOCK_UN)) }()
	again, err := o.marked(root)
	if err != nil || again != judged {
		return err
	}
	if err := o.at("judged"); err != nil {
		return err
	}
	return remove(root, markerName)
}

func remove(root int, name string) error {
	if err := unix.Unlinkat(root, name, 0); !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}

// name writes and syncs the marker under a name of its own and then links it to
// the marker's, which never replaces one.
func (o opener) name(root int, computerID string) (err error) {
	temporary := ".profile-" + NewID() + ".tmp"
	fd, err := unix.Openat(root, temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), temporary)
	defer func() { err = errors.Join(err, remove(root, temporary)) }()
	write := func() error {
		if err := o.at("temporary"); err != nil {
			return err
		}
		// Every identifier is of the marker's alphabet, which needs no escape.
		if _, err := fmt.Fprintf(file, `{"schema":"farol-native-profile/2","profileId":"%s","computerId":"%s"}`+"\n", NewID(), computerID); err != nil {
			return err
		}
		if err := o.at("written"); err != nil {
			return err
		}
		return file.Sync()
	}
	if err := errors.Join(write(), file.Close()); err != nil {
		return err
	}
	if err := o.at("synced"); err != nil {
		return err
	}
	if err := unix.Linkat(root, temporary, root, markerName, 0); err != nil {
		// Another provisioner named the profile first: the link finds its marker,
		// or this run's file is already gone as a leftover of a named profile.
		if errors.Is(err, unix.ENOENT) {
			if found, again := o.marked(root); again == nil && found.written {
				return nil
			}
		}
		if !errors.Is(err, unix.EEXIST) {
			return err
		}
	}
	return o.at("linked")
}

// publish gives the profile its identity where it has none: of two provisioners,
// one names the profile and both read that.
func (o opener) publish(root int, computerID string) error {
	found, err := o.marked(root)
	if err != nil {
		return err
	}
	if found.cut {
		if err := o.removeCut(root, found); err != nil {
			return err
		}
	}
	if !found.written {
		if err := o.name(root, computerID); err != nil {
			return err
		}
	}
	// What a killed run left unnamed goes only now that the profile is named, so
	// that no provisioner loses a file it still needs to name it.
	left, err := names(root, ".")
	if err != nil {
		return err
	}
	for _, name := range left {
		if markerUnpublished.MatchString(name) {
			if err := remove(root, name); err != nil {
				return err
			}
		}
	}
	// Also one that was here before, perhaps never synced, is durable before the
	// engine serves.
	fd, err := unix.Openat(root, markerName, markerOpen, 0)
	if err != nil {
		return err
	}
	return errors.Join(unix.Fsync(fd), unix.Close(fd))
}
