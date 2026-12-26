//go:build darwin || linux

package sweep

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
	deliveryrepo "github.com/legrch/farol/apps/engine/modules/release/infra/repos/delivery"
	"github.com/legrch/farol/pkg/durable"
	"github.com/legrch/farol/pkg/trace"
)

const (
	intentSchema = "farol.image-removal/1"
	// intentSuffix ends the name of the record beside the retired image.
	intentSuffix = ".json"
	// draft ends the name that a record has until all of it is on the disk.
	draft = ".new"
	// longest is what a record of the most entries needs, at some 200 bytes each.
	longest = most * 200
)

var (
	errIntent = errors.New("its removal record does not name it")
	errRecord = errors.New("its removal record is another one")
	errLong   = errors.New("its removal record is too long")
)

// intent is the permission to remove one object and the listed entries of it, whatever
// has their names. It is written before the image is renamed and goes when nothing is
// left of it.
type intent struct {
	Schema  string `json:"schema"`
	Folder  string `json:"folder"`
	Parent  place  `json:"parent"`
	Name    string `json:"name"`
	Retired string `json:"retired"`
	Image   place  `json:"image"`
	// Entries are what the image had when its content was measured.
	Entries inventory `json:"entries"`
}

type place struct {
	Device string `json:"device"`
	Inode  string `json:"inode"`
	Birth  string `json:"birth"`
}

// record is one record as an object: the file that was written or read.
type record struct {
	intent
	name string
	is   delivery.Identity
	data []byte
}

func intentOf(image sweep.Image, entries inventory) intent {
	return intent{
		Schema: intentSchema, Folder: image.Folder, Parent: place(image.Parent),
		Name: image.Name, Retired: image.Retired, Image: place(image.Is), Entries: entries,
	}
}

func (i intent) encode() ([]byte, error) {
	data, err := json.Marshal(i)
	return append(data, '\n'), err
}

// names is whether the record is that of the image as it was found. The number of
// a disk may be another one after a boot.
func (i intent) names(image sweep.Image, device uint64) bool {
	parent, is := delivery.Identity(i.Parent), delivery.Identity(i.Image)
	return i.Schema == intentSchema && i.Folder == image.Folder && i.Name == image.Name && i.Retired == image.Retired &&
		parent.Names(image.Parent, device) && is.Names(image.Is, device)
}

// retiredName is a name that nothing else has.
func retiredName() string {
	var random [16]byte
	// crypto/rand never fails: it ends the process instead.
	_, _ = rand.Read(random[:])
	return sweep.Prefix + hex.EncodeToString(random[:])
}

// write makes the record last before anything is renamed.
func (r *root) write(at *level, image sweep.Image, entries inventory) (record, error) {
	written := record{intent: intentOf(image, entries), name: image.Retired + intentSuffix}
	var err error
	if written.data, err = written.encode(); err != nil {
		return record{}, err
	} else if len(written.data) > longest {
		return record{}, errLong
	}
	if err := r.placed(at); err != nil {
		return record{}, err
	}
	trace.Step("write image removal")
	file, err := r.system.create(at.fd(), written.name+draft)
	if err != nil {
		return record{}, err
	}
	written.is, err = r.made(at, written.name+draft, file)
	if err := errors.Join(err, durable.Write(file, written.data, func() error { return r.system.sync(file) })); err != nil {
		return record{}, errors.Join(err, r.discard(at, written))
	}
	trace.Step("publish image removal")
	if err := r.change(at, written.name+draft, written.is, func(dir int) error {
		return r.system.move(dir, written.name+draft, written.name)
	}); err != nil {
		return record{}, errors.Join(err, r.discard(at, written))
	}
	if err := r.same(at, written); err != nil {
		return record{}, err
	}
	return written, r.system.sync(at.folder)
}

// made is which entry the new file is.
func (r *root) made(at *level, name string, file *os.File) (delivery.Identity, error) {
	is, _, _, err := r.system.entry(at.fd(), name)
	if err != nil {
		return delivery.Identity{}, err
	}
	var info unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &info); err != nil || !deliveryrepo.Leads(info, is) {
		return delivery.Identity{}, errors.Join(errRecord, err)
	}
	return is, nil
}

// discard takes the draft away, if that is what has its name.
func (r *root) discard(at *level, written record) error {
	name := written.name + draft
	return r.change(at, name, written.is, func(dir int) error { return r.system.unlink(dir, name, 0) })
}

// read is the record of a retired name. It has to be written as this package
// writes one.
func (r *root) read(at *level, retired string) (record, error) {
	name := retired + intentSuffix
	is, data, err := r.file(at, name)
	if err != nil {
		return record{}, err
	}
	found := record{name: name, is: is, data: data}
	if json.Unmarshal(data, &found.intent) != nil {
		return record{}, errIntent
	}
	if again, err := found.encode(); err != nil || !bytes.Equal(again, data) {
		return record{}, errors.Join(errIntent, err)
	}
	return found, nil
}

// file reads a private file, and says which entry was read.
func (r *root) file(at *level, name string) (delivery.Identity, []byte, error) {
	is, _, _, err := r.system.entry(at.fd(), name)
	if err != nil {
		return is, nil, err
	}
	data, _, err := deliveryrepo.ReadUpTo(at.fd(), name, longest)
	if err != nil {
		return is, nil, err
	}
	if now, _, _, err := r.system.entry(at.fd(), name); err != nil || now != is {
		return is, nil, errors.Join(errRecord, err)
	}
	return is, data, r.local(is)
}

// same is nil while the record is the very object with the very bytes.
func (r *root) same(at *level, held record) error {
	if is, data, err := r.file(at, held.name); err != nil || is != held.is || !bytes.Equal(data, held.data) {
		return errors.Join(errRecord, err)
	}
	return nil
}

// release drops the record of a retired image that is gone, if it is one of this
// folder: a file is not Farol's because of its name.
func (r *root) release(at *level, image sweep.Image) error {
	found, err := r.read(at, image.Retired)
	if err != nil {
		return err
	}
	image.Name, image.Is = found.Name, delivery.Identity(found.Image)
	image.Is.Device = r.is.Device
	if !named(image) || !found.names(image, r.device) {
		return errIntent
	}
	return r.drop(at, found)
}

// drop takes a record away, if that very one is what has its name.
func (r *root) drop(at *level, held record) error {
	if err := r.same(at, held); err != nil {
		return err
	}
	trace.Step("unlink image removal")
	if err := r.change(at, held.name, held.is, func(dir int) error { return r.system.unlink(dir, held.name, 0) }); err != nil {
		return err
	}
	return r.system.sync(at.folder)
}
