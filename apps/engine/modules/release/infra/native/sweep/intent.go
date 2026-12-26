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
)

var errIntent = errors.New("its removal record does not name it")

// intent is the permission to remove one object, whatever has its name. It is
// written before the image is renamed and goes when nothing is left of it.
type intent struct {
	Schema  string `json:"schema"`
	Folder  string `json:"folder"`
	Parent  place  `json:"parent"`
	Name    string `json:"name"`
	Retired string `json:"retired"`
	Image   place  `json:"image"`
}

type place struct {
	Device string `json:"device"`
	Inode  string `json:"inode"`
	Birth  string `json:"birth"`
}

func intentOf(image sweep.Image) intent {
	return intent{
		Schema: intentSchema, Folder: image.Folder, Parent: place(image.Parent),
		Name: image.Name, Retired: image.Retired, Image: place(image.Is),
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
func (r *root) write(in *os.File, image sweep.Image) error {
	data, err := intentOf(image).encode()
	if err != nil {
		return err
	}
	at, name := int(in.Fd()), image.Retired+intentSuffix
	trace.Step("write image removal")
	file, err := r.system.create(at, name+draft)
	if err != nil {
		return err
	}
	err = durable.Write(file, data, func() error { return r.system.sync(file) })
	if err == nil {
		trace.Step("publish image removal")
		err = r.system.move(at, name+draft, name)
	}
	if err != nil {
		return errors.Join(err, r.system.unlink(at, name+draft, 0))
	}
	return r.system.sync(in)
}

// read is the record of a retired name. It has to be written as this package
// writes one.
func (r *root) read(in *os.File, retired string) (intent, error) {
	data, _, err := deliveryrepo.Read(int(in.Fd()), retired+intentSuffix)
	if err != nil {
		return intent{}, err
	}
	var value intent
	if json.Unmarshal(data, &value) != nil {
		return intent{}, errIntent
	}
	if again, err := value.encode(); err != nil || !bytes.Equal(again, data) {
		return intent{}, errors.Join(errIntent, err)
	}
	return value, nil
}

// release drops the record of a retired image that is gone, if it is one of this
// folder: a file is not Farol's because of its name.
func (r *root) release(in *os.File, image sweep.Image) error {
	record, err := r.read(in, image.Retired)
	if err != nil {
		return err
	}
	image.Name, image.Is = record.Name, delivery.Identity(record.Image)
	image.Is.Device = r.is.Device
	if !named(image) || !record.names(image, r.device) {
		return errIntent
	}
	return r.drop(in, image.Retired)
}

// drop takes the record of a retired name away.
func (r *root) drop(in *os.File, retired string) error {
	name := retired + intentSuffix
	_, mode, uid, err := r.system.entry(int(in.Fd()), name)
	if err != nil {
		return err
	}
	if mode&unix.S_IFMT != unix.S_IFREG || mode&all != 0 || int(uid) != os.Getuid() {
		return errIntent
	}
	trace.Step("unlink image removal")
	if err := r.system.unlink(int(in.Fd()), name, 0); err != nil {
		return err
	}
	return r.system.sync(in)
}
