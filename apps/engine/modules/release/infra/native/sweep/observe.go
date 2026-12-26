//go:build darwin || linux

package sweep

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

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

	application = "Farol.app"
	identity    = application + "/Contents/Resources/app/build-identity.json"
)

var (
	operationName = regexp.MustCompile(`^[a-f0-9]{32}$`)
	captureName   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	recordName    = regexp.MustCompile(`^\.spent-[a-f0-9]{32}\.json$`)

	errJournal  = errors.New("its journal cannot be read")
	errNoIntent = errors.New("no record allows its removal")
	errContents = errors.New("more than an application")
)

// Settle finds the images of every operation and the captures.
func (r *root) Settle() (*client.SweepFound, error) {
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
	if _, err := r.own(r.folder, name, all); err != nil {
		return err
	}
	folder, parent, err := r.enter(r.folder, name)
	if err != nil {
		return err
	}
	// It was only read.
	defer func() { _ = folder.Close() }()
	names, err := folder.Readdirnames(-1)
	if err != nil {
		return err
	}
	slices.Sort(names)
	images := r.begun(found, folder, names, sweep.Image{Folder: name, Parent: parent})
	for _, live := range names {
		image := sweep.Image{Folder: name, Name: live, Parent: parent}
		if !named(image) {
			continue
		}
		if image.Is, err = r.own(folder, live, others); err != nil {
			keep(found, name, live, err)
			continue
		}
		if name == sweep.Captures {
			whole, build := r.capture(folder, live)
			if !whole {
				continue
			}
			image.Build = build
		} else if err := r.bundle(folder, live); err != nil {
			keep(found, name, live, err)
			continue
		}
		images = append(images, image)
	}
	if len(images) == 0 {
		return nil
	}
	if name != sweep.Captures {
		phase, err := phaseOf(folder, name)
		if err != nil {
			return err
		}
		for at := range images {
			images[at].Phase = phase
		}
	}
	found.Images = append(found.Images, images...)
	return nil
}

// named is whether the image has the name of one.
func named(image sweep.Image) bool {
	if image.Folder == sweep.Captures {
		return captureName.MatchString(image.Name)
	}
	return slices.Contains(sweep.Bundles(), image.Name)
}

// begun finds the images whose removal has begun. A record without a retired image
// has nothing left to allow, because it was written before the rename or everything
// is removed. Whatever else is doubtful stays, with its record.
func (r *root) begun(found *client.SweepFound, folder *os.File, names []string, like sweep.Image) []sweep.Image {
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
		if _, _, _, err := r.system.entry(int(folder.Fd()), image.Retired); errors.Is(err, unix.ENOENT) {
			if err := r.drop(folder, image.Retired); err != nil {
				keep(found, like.Folder, name, err)
			}
			continue
		}
		if err := r.permitted(folder, &image); err != nil {
			keep(found, like.Folder, image.Retired, err)
			continue
		}
		images = append(images, image)
	}
	return images
}

// permitted completes a retired image by its record, if that is what has the name.
func (r *root) permitted(folder *os.File, image *sweep.Image) error {
	record, err := r.read(folder, image.Retired)
	if err != nil {
		return err
	}
	image.Name = record.Name
	if image.Is, err = r.own(folder, image.Retired, others); err != nil {
		return err
	}
	if !named(*image) || !record.names(*image, r.device) {
		return errIntent
	}
	_, _, _, err = r.system.entry(int(folder.Fd()), image.Name)
	image.Again = err == nil
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

// bundle is nil for what has nothing but the contents of an application: a folder
// that somebody else put there under the same name may have more.
func (r *root) bundle(in *os.File, name string) error {
	folder, _, err := r.enter(in, name)
	if err != nil {
		return err
	}
	names, err := folder.Readdirnames(-1)
	if err := errors.Join(err, folder.Close()); err != nil {
		return err
	}
	if len(names) > 1 || len(names) == 1 && names[0] != "Contents" {
		return errContents
	}
	return nil
}

// capture is whether the folder is the private copy of one build and nothing
// else, and what that copy says it was built as.
func (r *root) capture(captures *os.File, name string) (bool, string) {
	if _, err := r.own(captures, name, all); err != nil {
		return false, ""
	}
	folder, _, err := r.enter(captures, name)
	if err != nil {
		return false, ""
	}
	// It was only read.
	defer func() { _ = folder.Close() }()
	if names, err := folder.Readdirnames(-1); err != nil || !slices.Equal(names, []string{application}) {
		return false, ""
	}
	fd, err := unix.Openat(int(folder.Fd()), identity, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return true, ""
	}
	file := os.NewFile(uintptr(fd), identity)
	defer func() { _ = file.Close() }()
	var said struct {
		BuildID string `json:"buildId"`
	}
	data, err := io.ReadAll(io.LimitReader(file, codec.MaxRecordBytes))
	if err != nil || json.Unmarshal(data, &said) != nil {
		return true, ""
	}
	return true, said.BuildID
}

func phaseOf(folder *os.File, operation string) (string, error) {
	data, _, err := deliveryrepo.Read(int(folder.Fd()), "journal.json")
	if err != nil {
		return "", errors.Join(errJournal, err)
	}
	journal, err := codec.ReadJournal(data)
	if err != nil || journal.ID != operation {
		return "", errJournal
	}
	return journal.Phase, nil
}

// Phase reads the journal beside the image again.
func (r *root) Phase(image sweep.Image) (string, error) {
	folder, err := r.parent(image)
	if err != nil {
		return "", err
	}
	defer func() { _ = folder.Close() }()
	return phaseOf(folder, image.Folder)
}
