//go:build darwin || linux

package delivery

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
	"github.com/legrch/farol/pkg/trace"
)

var errChanged = errors.New("not the folder that was made")

// Make makes the folder of a download.
func (r *Repo) Make(root, name string) (delivery.Identity, error) {
	directory, err := stage.Private(root)
	if err != nil {
		return delivery.Identity{}, err
	}
	defer func() { _ = directory.Close() }()
	trace.Step("mkdir download")
	if err := unix.Mkdirat(int(directory.Fd()), name, 0o700); err != nil {
		return delivery.Identity{}, err
	}
	found, err := look(int(directory.Fd()), name)
	switch {
	case err != nil:
		return delivery.Identity{}, err
	case found == nil || !found.Private:
		return delivery.Identity{}, errChanged
	}
	return found.Identity, nil
}

// Look is what the name leads to now.
func (r *Repo) Look(root, name string) (*repo.DeliveryFound, error) {
	directory, err := stage.Private(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	return look(int(directory.Fd()), name)
}

func look(at int, name string) (*repo.DeliveryFound, error) {
	is, mode, uid, err := Metadata(at, name)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return &repo.DeliveryFound{Identity: is, Private: mode&unix.S_IFMT == unix.S_IFDIR && mode&0o077 == 0 && int(uid) == os.Getuid()}, nil
}

// Drop removes an empty folder.
func (r *Repo) Drop(root, name string) error {
	directory, err := stage.Private(root)
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	if err := r.system.unlink(int(directory.Fd()), name, unix.AT_REMOVEDIR); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}

// Retire removes the folder by a name that nothing else uses. A name is no
// identity, so it is renamed first and looked at again: another folder that had
// taken the name goes back, or stays under the new one if it cannot.
func (r *Repo) Retire(root, name string, is delivery.Identity) error {
	directory, err := stage.Private(root)
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	at, removing := int(directory.Fd()), name+delivery.RemovingSuffix
	trace.Step("rename download.removing")
	if err := r.system.rename(at, name, at, removing); errors.Is(err, unix.ENOENT) {
		// Nothing of it is left.
		return nil
	} else if err != nil {
		return err
	}
	if found, err := look(at, removing); err != nil || found == nil || !found.Private || found.Identity != is {
		if taken, err := look(at, name); err != nil || taken != nil || r.system.rename(at, removing, at, name) != nil {
			return delivery.Uncertain(delivery.FolderDisplaced)
		}
		return delivery.Uncertain(delivery.FolderChanged)
	}
	return r.Remove(root, removing, is)
}

// Remove empties the folder through its own descriptor, so what takes its name
// meanwhile keeps its content, and then removes the name.
func (r *Repo) Remove(root, name string, is delivery.Identity) error {
	trace.Step("rm download.removing")
	held, err := hold(root, name)
	if err != nil {
		return err
	}
	defer held.close()
	if held.is != is {
		return errChanged
	}
	names, err := held.itself.Readdirnames(-1)
	if err != nil {
		return err
	}
	for _, entry := range names {
		if err := r.system.clear(held.below, entry); err != nil {
			return err
		}
	}
	if err := r.system.unlink(int(held.in.Fd()), name, unix.AT_REMOVEDIR); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return r.system.sync(held.in)
}

// holding is a private folder of the update root that is held: what is read and
// removed through it is in this very one, whatever takes its name.
type holding struct {
	in, itself *os.File
	below      *os.Root
	name       string
	is         delivery.Identity
}

func hold(root, name string) (*holding, error) {
	in, err := stage.Private(root)
	if err != nil {
		return nil, err
	}
	f := &holding{in: in, name: name}
	if f.below, err = os.OpenRoot(filepath.Join(root, name)); err == nil {
		f.itself, err = f.below.Open(".")
	}
	var found *repo.DeliveryFound
	if err == nil {
		found, err = look(int(in.Fd()), name)
	}
	if err == nil && (found == nil || !found.Private) {
		err = errChanged
	}
	if err == nil {
		f.is = found.Identity
		err = f.placed()
	}
	if err != nil {
		f.close()
		return nil, err
	}
	return f, nil
}

// placed is nil while the name still leads to the held folder.
func (f *holding) placed() error {
	var opened unix.Stat_t
	found, err := look(int(f.in.Fd()), f.name)
	if err != nil || found == nil || found.Identity != f.is || unix.Fstat(int(f.itself.Fd()), &opened) != nil || !Leads(opened, f.is) {
		return errors.Join(errChanged, err)
	}
	return nil
}

func (f *holding) close() {
	if f.itself != nil {
		_ = f.itself.Close()
	}
	if f.below != nil {
		_ = f.below.Close()
	}
	_ = f.in.Close()
}
