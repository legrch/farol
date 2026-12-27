//go:build darwin || linux

package profile

import (
	"errors"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

// directory is the profile's name in its state directory.
const directory = "go-core"

// opaque is the identifier alphabet of a marker. A Computer ID may begin with
// punctuation, unlike a binding's profile ID.
var opaque = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,120}$`)

// Opened is the profile of one state directory.
type Opened struct {
	Binding Binding
	// Create says that no engine has served the profile, so its stores are made.
	Create bool
	// Mutations says that the profile is of version 2 and may be written by
	// settings mutations.
	Mutations bool
}

// opener is one opening. step runs after each effect of a first run and before
// a marker is opened or read; read replaces the reading of one. Only tests set
// either, to stop, fail or interfere.
type opener struct {
	step func(string) error
	read func(int, []byte) (int, error)
}

// Open opens the profile in a private state directory for the Computer, and
// makes what a profile no engine has served still lacks. It asks to create until
// an Access Store is published there, and then only to open: a store that was
// lost is never made again. A refusal is a *Failure without a path or OS text.
func Open(stateDirectory, computerID string) (Opened, error) {
	return opener{}.open(stateDirectory, computerID, false)
}

// OpenExisting selects an existing profile only. It makes, repairs and removes
// nothing, and a version 2 profile gains no mutation writer.
func OpenExisting(stateDirectory, computerID string) (Opened, error) {
	return opener{}.open(stateDirectory, computerID, true)
}

func (o opener) at(name string) error {
	if o.step == nil {
		return nil
	}
	return o.step(name)
}

func (o opener) open(state, computerID string, existing bool) (opened Opened, err error) {
	if (runtime.GOOS != "darwin" && runtime.GOOS != "linux") || !opaque.MatchString(computerID) || state != "/" && !ValidPath(state) {
		return Opened{}, Fail(Storage)
	}
	defer func() {
		if err != nil {
			opened, err = Opened{}, refusal(err)
		}
	}()
	parent, err := pin(unix.AT_FDCWD, state, state)
	if err != nil {
		return opened, err
	}
	defer parent.close()
	path := filepath.Join(state, directory)
	created := false
	if !existing {
		if created, err = makeDirectory(parent.fd, directory); err != nil {
			return opened, err
		}
		if err = o.at("root"); err != nil {
			return opened, err
		}
	}
	if err = parent.unchanged(); err != nil {
		return opened, err
	}
	root, err := pin(parent.fd, directory, path)
	if err != nil {
		return opened, err
	}
	defer root.close()
	first := !existing && created
	if !existing && !first {
		if first, err = neverServed(root.fd); err != nil {
			return opened, err
		}
	}
	if first {
		// Nothing of a newer build's profile is made or rewritten.
		if err = o.preflight(root.fd, computerID); err != nil {
			return opened, err
		}
		if err = o.provision(parent, root, computerID); err != nil {
			return opened, err
		}
	}
	profileID, version, err := o.marker(root.fd, computerID)
	if err != nil {
		return opened, err
	}
	// Existing missing Task storage fails here: open never provisions or repairs it.
	children := []string{"computer", "chat", "task"}
	// Version 1 stays readable without gaining a mutation writer or migration.
	// Version 2 never recreates a lost journal child on open.
	if version == 2 && !existing {
		children = append(children, "computer/mutations")
	}
	for _, name := range children {
		child, err := pin(root.fd, name, filepath.Join(path, name))
		if err != nil {
			return opened, err
		}
		child.close()
	}
	if err = errors.Join(root.unchanged(), parent.unchanged()); err != nil {
		return opened, err
	}
	return Opened{
		Binding: Binding{ProfileID: profileID, Root: path, Device: uint64(root.stat.Dev), Inode: root.stat.Ino},
		Create:  first, Mutations: version == 2 && !existing,
	}, nil
}

// refusal keeps a classified failure, names a disk that takes no write, and
// answers everything else as unusable storage.
func refusal(err error) error {
	var failure *Failure
	switch {
	case errors.Is(err, unix.ENOSPC):
		return Fail(DiskFull)
	case errors.Is(err, unix.EDQUOT):
		return Fail(DiskQuota)
	case errors.Is(err, unix.EROFS):
		return Fail(DiskReadOnly)
	case errors.As(err, &failure):
		return Fail(failure.Code)
	}
	return Fail(Storage)
}

// pinned is a private directory held open: this user's, mode 0700, reached by
// its own real path.
type pinned struct {
	fd     int
	parent int
	name   string
	stat   unix.Stat_t
}

func private(stat unix.Stat_t) bool {
	return uint32(stat.Mode)&unix.S_IFMT == unix.S_IFDIR && stat.Uid == Native{}.Uid() && uint32(stat.Mode)&0777 == 0700
}

// pin opens name under parent; path is the real path it has to be.
func pin(parent int, name, path string) (pinned, error) {
	fd, err := unix.Openat(parent, name, OpenFlags, 0)
	if err != nil {
		return pinned{}, err
	}
	p := pinned{fd: fd, parent: parent, name: name}
	err = unix.Fstat(fd, &p.stat)
	if err == nil {
		var physical string
		physical, err = Native{}.PhysicalPath(fd)
		if err == nil && (physical != path || !private(p.stat)) {
			err = Fail(Storage)
		}
	}
	if err != nil {
		p.close()
		return pinned{}, err
	}
	return p, nil
}

// unchanged refuses where the name no longer holds this very private directory.
func (p pinned) unchanged() error {
	var named unix.Stat_t
	if err := unix.Fstatat(p.parent, p.name, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if !private(named) || named.Dev != p.stat.Dev || named.Ino != p.stat.Ino {
		return Fail(Storage)
	}
	return nil
}

func (p pinned) close() { _ = unix.Close(p.fd) }

// Admit qualifies the whole chain of an opened profile's root before anything
// is composed over it.
func Admit(binding Binding) error {
	qualified, err := Qualify(binding)
	if err != nil {
		var failure *Failure
		if errors.As(err, &failure) && failure.Code == Refused {
			return Fail(PathRefused)
		}
		return err
	}
	return qualified.Close()
}

// AdmitHome qualifies the selected HOME, an absolute clean path: a directory of
// this user that no other can write or replace.
func AdmitHome(home string) error {
	uid := Native{}.Uid()
	path := "/"
	for _, name := range append([]string{""}, strings.Split(home[1:], "/")...) {
		path = filepath.Join(path, name)
		var stat unix.Stat_t
		if err := unix.Lstat(path, &stat); err != nil {
			return Fail(PathRefused)
		}
		meta := metadata(stat)
		// A link is no directory, so no component of HOME is one.
		if !DirectoryValid(meta, uid, false) || path == home && meta.UID != uid {
			return Fail(PathRefused)
		}
	}
	// Where names have no case, another spelling of HOME would go on as its path.
	fd, err := unix.Open(home, OpenFlags, 0)
	if err != nil {
		return Fail(PathRefused)
	}
	defer unix.Close(fd)
	if physical, err := (Native{}).PhysicalPath(fd); err != nil || physical != home {
		return Fail(PathRefused)
	}
	return nil
}
