//go:build darwin || linux

package sweep

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	deliveryrepo "github.com/legrch/farol/apps/engine/modules/release/infra/repos/delivery"
)

const (
	// others is what nobody else may do in an image: write.
	others = 0o022
	// all is what nobody else may do in the folder of an operation or a capture.
	all = 0o077

	identity = "build-identity.json"
)

var (
	operationName = regexp.MustCompile(`^[a-f0-9]{32}$`)
	recordName    = regexp.MustCompile(`^\.spent-[a-f0-9]{32}\.json$`)

	errJournal  = errors.New("its journal cannot be read")
	errNoIntent = errors.New("no record allows its removal")
)

// Settle finds the images of every operation and the captures.
func (r *root) Settle(ctx context.Context) (*client.SweepFound, error) {
	names, err := r.folder.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	found := &client.SweepFound{}
	for _, name := range names {
		if name != sweep.Captures && !operationName.MatchString(name) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := r.folderOf(found, name); err != nil {
			keep(found, name, "", err)
		}
	}
	return found, nil
}

func keep(found *client.SweepFound, folder, name string, err error) {
	at := folder
	if name != "" {
		at += "/" + name
	}
	found.Kept = append(found.Kept, at+": "+err.Error())
}

func (r *root) folderOf(found *client.SweepFound, name string) error {
	parent, err := r.own(r.folder, name, all)
	if err != nil {
		return err
	}
	return r.down(r.top(), name, "", parent, func(at *level) error {
		names, err := at.folder.Readdirnames(-1)
		if err != nil {
			return err
		}
		slices.Sort(names)
		like := sweep.Image{Folder: name, Parent: parent}
		images := r.begun(found, at, names, like)
		for _, live := range names {
			image := like
			if image.Name = live; !named(image) {
				continue
			}
			mask := uint32(others)
			if name == sweep.Captures {
				mask = all
			}
			if image.Is, err = r.own(at.folder, live, mask); err != nil {
				keep(found, name, live, err)
				continue
			}
			if name == sweep.Captures {
				image.Build = r.builtAs(at.folder, live)
			}
			images = append(images, image)
		}
		if len(images) == 0 {
			return nil
		}
		journal := &codec.Journal{}
		if name != sweep.Captures {
			if journal, err = journalOf(at, name); err != nil {
				return err
			}
		}
		for _, image := range images {
			image.Phase = journal.Phase
			image.Digest = image.Recorded(journal.Source.Digest, journal.Target.Digest)
			found.Images = append(found.Images, image)
		}
		return nil
	})
}

// named is whether the image has the name of one.
func named(image sweep.Image) bool {
	if image.Folder == sweep.Captures {
		return hexdigest.Valid(image.Name)
	}
	return slices.Contains(sweep.Bundles(), image.Name)
}

// begun finds the images whose removal has begun. A record without a retired image
// has nothing left to allow, because it was written before the rename or everything
// is removed. Whatever else is doubtful stays, a record that is not whole included.
func (r *root) begun(found *client.SweepFound, at *level, names []string, like sweep.Image) []sweep.Image {
	var images []sweep.Image
	for _, name := range names {
		if !strings.HasPrefix(name, sweep.Prefix) {
			continue
		}
		if !recordName.MatchString(name) {
			if !slices.Contains(names, name+intentSuffix) || !recordName.MatchString(name+intentSuffix) {
				keep(found, like.Folder, name, errNoIntent)
			}
			continue
		}
		image := like
		image.Retired = strings.TrimSuffix(name, intentSuffix)
		if _, _, _, err := r.system.entry(at.fd(), image.Retired); errors.Is(err, unix.ENOENT) {
			if err := r.release(at, image); err != nil {
				keep(found, like.Folder, name, err)
			}
			continue
		}
		if err := r.permitted(at, &image); err != nil {
			keep(found, like.Folder, image.Retired, err)
			continue
		}
		images = append(images, image)
	}
	return images
}

// permitted completes a retired image by its record, if that is what has the name.
func (r *root) permitted(at *level, image *sweep.Image) error {
	found, err := r.read(at, image.Retired)
	if err != nil {
		return err
	}
	image.Name = found.Name
	if image.Is, err = r.own(at.folder, image.Retired, others); err != nil {
		return err
	}
	if !named(*image) || !found.names(*image, r.device) {
		return errIntent
	}
	// A link, or whatever else is no image, may still lead to the retired one.
	is, err := r.own(at.folder, image.Name, others)
	image.Again = err == nil && is != image.Is
	r.records[image.Retired] = found
	return nil
}

// builtAs is which build a capture says it is, and nothing if it does not. It only
// spares the running build to be measured when no other image is there, and allows
// nothing.
func (r *root) builtAs(in *os.File, capture string) string {
	app, err := r.into(in, capture, application, "Contents", "Resources", "app")
	if err != nil {
		return ""
	}
	// Both were only read.
	defer func() { _ = app.Close() }()
	fd, err := unix.Openat(int(app.Fd()), identity, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return ""
	}
	file := os.NewFile(uintptr(fd), identity)
	defer func() { _ = file.Close() }()
	var said struct {
		BuildID string `json:"buildId"`
	}
	data, err := io.ReadAll(io.LimitReader(file, codec.MaxRecordBytes))
	if err != nil || json.Unmarshal(data, &said) != nil {
		return ""
	}
	return said.BuildID
}

func journalOf(at *level, operation string) (*codec.Journal, error) {
	data, _, err := deliveryrepo.Read(at.fd(), "journal.json")
	if err != nil {
		return nil, errors.Join(errJournal, err)
	}
	journal, err := codec.ReadJournal(data)
	if err != nil || journal.ID != operation {
		return nil, errJournal
	}
	return journal, nil
}

// Phase reads the journal beside the image again.
func (r *root) Phase(image sweep.Image) (string, error) {
	var phase string
	err := r.parent(image, func(at *level) error {
		journal, err := journalOf(at, image.Folder)
		if err == nil {
			phase = journal.Phase
		}
		return err
	})
	return phase, err
}
