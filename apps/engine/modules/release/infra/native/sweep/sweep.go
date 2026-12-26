//go:build darwin || linux

// Package sweep reaches the application images below the folder of updates. A path
// can lead elsewhere a moment later, so the folder is opened once and everything is
// reached from there without following a link, and must be on its disk. A name is no
// identity either: which object may be removed is written down before it is renamed,
// and only that object is removed.
package sweep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
	deliveryrepo "github.com/legrch/farol/apps/engine/modules/release/infra/repos/delivery"
	"github.com/legrch/farol/pkg/durable"
)

var (
	errVolume  = errors.New("on another volume")
	errChanged = errors.New("changed")
	errForeign = errors.New("not a private folder of this user")
	errBirth   = errors.New("the disk does not say when it was made")
)

// system is the steps that a test can make fail or answer otherwise.
type system struct {
	entry  func(at int, name string) (is delivery.Identity, mode, uid uint32, err error)
	create func(dir int, name string) (*os.File, error)
	move   func(dir int, from, to string) error
	unlink func(dir int, name string, flags int) error
	sync   func(*os.File) error
	used   func(ctx context.Context, profile string) ([]string, error)
}

// Disk is the disk of this machine.
type Disk struct{ system system }

// New uses the disk of this machine.
func New() Disk {
	return Disk{system{entry: deliveryrepo.Metadata, create: durable.Create, move: move, unlink: unix.Unlinkat, sync: (*os.File).Sync, used: used}}
}

// root is one held folder of updates.
type root struct {
	system system
	path   string
	folder *os.File
	is     delivery.Identity
	device uint64
}

var _ client.SweepDisk = Disk{}

// Open holds the folder of updates.
func (d Disk) Open(path string) (client.SweepRoot, error) {
	folder, err := stage.Private(path)
	if err != nil {
		return nil, err
	}
	is, _, _, err := d.system.entry(int(folder.Fd()), ".")
	device, parsed := strconv.ParseUint(is.Device, 10, 64)
	if err := errors.Join(err, parsed); err != nil {
		return nil, errors.Join(err, folder.Close())
	}
	return &root{system: d.system, path: path, folder: folder, is: is, device: device}, nil
}

// Close lets the folder go. It was only read.
func (r *root) Close() { _ = r.folder.Close() }

func (r *root) profile() string { return filepath.Dir(r.path) }

// enter opens a folder in the opened one, not through a link and only on the disk
// of the folder of updates: a volume may be mounted on any of them.
func (r *root) enter(in *os.File, name string) (*os.File, delivery.Identity, error) {
	fd, err := unix.Openat(int(in.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, delivery.Identity{}, err
	}
	folder := os.NewFile(uintptr(fd), name)
	is, _, _, err := r.system.entry(fd, ".")
	if err == nil && is.Device != r.is.Device {
		err = errVolume
	}
	if err != nil {
		return nil, is, errors.Join(err, folder.Close())
	}
	return folder, is, nil
}

// own is which folder has the name, if it is one of this user's own that nobody
// else may do what is in mask in.
func (r *root) own(in *os.File, name string, mask uint32) (delivery.Identity, error) {
	is, mode, uid, err := r.system.entry(int(in.Fd()), name)
	switch {
	case err != nil:
		return is, err
	case !foldered(mode, uid, mask):
		return is, errForeign
	case is.Device != r.is.Device:
		return is, errVolume
	case is.Birth == "" || is.Birth == "0":
		// Another folder may have been given the same inode since.
		return is, errBirth
	}
	return is, nil
}

func foldered(mode, uid, mask uint32) bool {
	return mode&unix.S_IFMT == unix.S_IFDIR && mode&mask == 0 && int(uid) == os.Getuid()
}

// parent opens the folder that has the image: the very one it was found in, while
// the folder of updates is still where the profile has it.
func (r *root) parent(image sweep.Image) (*os.File, error) {
	if is, _, _, err := r.system.entry(unix.AT_FDCWD, r.path); err != nil || is != r.is {
		return nil, errors.Join(errChanged, err)
	}
	folder, is, err := r.enter(r.folder, image.Folder)
	if err != nil {
		return nil, err
	}
	if is != image.Parent {
		return nil, errors.Join(errChanged, folder.Close())
	}
	return folder, nil
}

// into opens a folder further down, one by one.
func (r *root) into(in *os.File, names ...string) (*os.File, error) {
	at := in
	for _, name := range names {
		next, _, err := r.enter(at, name)
		if at != in {
			// It was only read.
			_ = at.Close()
		}
		if err != nil {
			return nil, err
		}
		at = next
	}
	return at, nil
}

// open opens the image itself, by the name it has now.
func (r *root) open(in *os.File, image sweep.Image) (*os.File, error) {
	if is, err := r.own(in, image.Now(), others); err != nil || is != image.Is {
		return nil, errors.Join(errChanged, err)
	}
	folder, is, err := r.enter(in, image.Now())
	if err != nil {
		return nil, err
	}
	if is != image.Is {
		return nil, errors.Join(errChanged, folder.Close())
	}
	return folder, nil
}
