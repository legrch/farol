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
	contents    = "Contents"
	staged      = "staged.app"
	identity    = "build-identity.json"
	finder      = ".DS_Store"
)

var (
	operationName = regexp.MustCompile(`^[a-f0-9]{32}$`)
	captureName   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	recordName    = regexp.MustCompile(`^\.spent-[a-f0-9]{32}\.json$`)

	errJournal  = errors.New("its journal cannot be read")
	errNoIntent = errors.New("no record allows its removal")
	errContents = errors.New("more than an application")
	errLayout   = errors.New("not laid out as the application")
	errIdentity = errors.New("it does not say which build it is")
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
			_, err = r.own(folder, live, all)
		}
		if err == nil {
			image.Build, err = r.layout(folder, image)
		}
		if err != nil {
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
// is removed. Whatever else is doubtful stays, a record that is not whole included.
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
			if err := r.release(folder, image); err != nil {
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

// top is nil for an image that has nothing beside the application, at the top and,
// in a capture, beside the contents of the application. Half of one passes.
func (r *root) top(in *os.File, image sweep.Image) error {
	if image.Folder != sweep.Captures {
		return r.alone(in, image.Now(), contents)
	}
	if err := r.alone(in, image.Now(), application); err != nil {
		return err
	}
	folder, err := r.into(in, image.Now())
	if err != nil {
		return err
	}
	// It was only read.
	defer func() { _ = folder.Close() }()
	if err := r.alone(folder, application, contents); !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}

// alone is nil for a folder that has at most the one entry, and the file that the
// Finder leaves in a folder that somebody opened.
func (r *root) alone(in *os.File, name, only string) error {
	folder, err := r.into(in, name)
	if err != nil {
		return err
	}
	// It was only read.
	defer func() { _ = folder.Close() }()
	names, err := folder.Readdirnames(-1)
	if err != nil {
		return err
	}
	for _, one := range names {
		if one != only && (one != finder || !r.regular(folder, one)) {
			return errContents
		}
	}
	return nil
}

func (r *root) regular(in *os.File, name string) bool {
	_, mode, _, err := r.system.entry(int(in.Fd()), name)
	return err == nil && mode&unix.S_IFMT == unix.S_IFREG
}

// layout is nil for an image that is laid out as the application is. Of a capture it
// says what that was built as, and a capture has to say it.
func (r *root) layout(in *os.File, image sweep.Image) (string, error) {
	if err := r.top(in, image); err != nil {
		return "", err
	}
	path := []string{image.Name, contents}
	if image.Folder == sweep.Captures {
		path = []string{image.Name, application, contents}
	}
	inside, err := r.into(in, path...)
	if errors.Is(err, unix.ENOENT) && image.Name == staged {
		return "", nil
	} else if err != nil {
		return "", errors.Join(errLayout, err)
	}
	// It was only read.
	defer func() { _ = inside.Close() }()
	app, err := r.into(inside, "Resources", "app")
	if errors.Is(err, errVolume) {
		return "", err
	}
	if err != nil || !r.regular(inside, "Info.plist") {
		if app != nil {
			_ = app.Close()
		}
		if image.Name == staged && stopped(inside) {
			return "", nil
		}
		return "", errors.Join(errLayout, err)
	}
	defer func() { _ = app.Close() }()
	if image.Folder != sweep.Captures {
		return "", nil
	}
	return builtAs(app)
}

// stopped is whether the contents may be those of a copy that was stopped: a part of
// what an application has, in any order, and nothing else.
func stopped(inside *os.File) bool {
	names, err := inside.Readdirnames(-1)
	return err == nil && !slices.ContainsFunc(names, func(name string) bool {
		return !slices.Contains([]string{"Frameworks", "Info.plist", "MacOS", "Resources", "_CodeSignature"}, name)
	})
}

func builtAs(app *os.File) (string, error) {
	fd, err := unix.Openat(int(app.Fd()), identity, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", errors.Join(errIdentity, err)
	}
	file := os.NewFile(uintptr(fd), identity)
	// It was only read.
	defer func() { _ = file.Close() }()
	var said struct {
		Product string `json:"product"`
		BuildID string `json:"buildId"`
	}
	data, err := io.ReadAll(io.LimitReader(file, codec.MaxRecordBytes))
	if err != nil || json.Unmarshal(data, &said) != nil || said.Product != "Farol" || said.BuildID == "" {
		return "", errors.Join(errIdentity, err)
	}
	return said.BuildID, nil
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
