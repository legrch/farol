// Package custody keeps the connector's private control plane key file.
// No error carries the key.
package custody

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/durable"
	"github.com/legrch/farol/pkg/id"
	"golang.org/x/sys/unix"
)

const name = "control-plane-api-key"

// temporaries are the names Store gives the sibling it writes. An engine that
// dies before the rename leaves the key in one.
var temporaries = regexp.MustCompile(`^\.` + name + `\.[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\.tmp$`)

var (
	errRoot    = errors.New("CONNECTOR_CREDENTIAL_ROOT_NOT_ABSOLUTE")
	errUnsafe  = errors.New("CONNECTOR_CREDENTIAL_UNSAFE")
	errInvalid = errors.New("CONNECTOR_CREDENTIAL_INVALID")
	errMissing = errors.New("CONNECTOR_CREDENTIAL_MISSING")
)

// File is the key file of one private folder.
type File struct {
	root string
	// commit is asked once the new bytes are durable beside the file, rename puts
	// them in its place, synced is asked once the replacement must be durable, and
	// looked between the look at a saved file and its open.
	commit func() error
	rename func(from, to string) error
	synced func(string) error
	looked func()
}

var _ repo.CredentialFile = (*File)(nil)

// The folder of the key sits beside the state directory, not under it.
const (
	privateName = "farol-private"
	folderName  = "secure-mcp-connector"
)

// Folder is the folder of the key beside the state directory.
func Folder(state string) string {
	return filepath.Join(filepath.Dir(state), privateName, folderName)
}

// Open names the folder of the key. Nothing is read or written yet.
func Open(root string) (*File, error) {
	if !filepath.IsAbs(root) {
		return nil, errRoot
	}
	return &File{root: filepath.Clean(root), commit: func() error { return nil }, rename: os.Rename, synced: durable.Directory, looked: func() {}}, nil
}

func (f *File) path() string {
	return filepath.Join(f.root, name)
}

// prepare makes the folder private.
func (f *File) prepare() error {
	if err := os.MkdirAll(f.root, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(f.root)
	if err != nil {
		return err
	}
	if !info.IsDir() || !owned(info) {
		return errUnsafe
	}
	if info.Mode().Perm()&0o077 != 0 {
		return os.Chmod(f.root, 0o700)
	}
	return nil
}

// check reads the saved file's own facts: a regular file with one name that
// only its owner can reach. found is false where there is none.
func (f *File) check() (bool, error) {
	info, err := os.Lstat(f.path())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}
	if !private(info) {
		return false, errUnsafe
	}
	return true, nil
}

// private is a regular file with one name that only its owner can reach.
func private(info fs.FileInfo) bool {
	held, ok := info.Sys().(*syscall.Stat_t)
	return ok && descriptor.Plain(unix.Stat_t{Mode: held.Mode, Uid: held.Uid, Nlink: held.Nlink})
}

func owned(info fs.FileInfo) bool {
	held, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(held.Uid) == os.Geteuid()
}

// Stored reports whether a key is saved: a private file which this process can
// open. One it cannot open is an error and not an absent key. No byte of the key
// is read, and the error names neither the path nor the key.
func (f *File) Stored() (bool, error) {
	stored, err := f.opens()
	var at *fs.PathError
	if errors.As(err, &at) {
		return false, at.Err
	}
	return stored, err
}

// opens looks at the saved file and then at what an open of it gives.
func (f *File) opens() (bool, error) {
	if err := f.prepare(); err != nil {
		return false, err
	}
	if found, err := f.check(); err != nil || !found {
		return false, err
	}
	f.looked()
	file, err := os.OpenFile(f.path(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	if !private(info) {
		return false, errUnsafe
	}
	return true, nil
}

// Digest identifies the saved key; it is false where none is saved. A file
// longer than any key is unsafe and is not read to its end.
func (f *File) Digest() (string, bool, error) {
	stored, err := f.Stored()
	if err != nil || !stored {
		return "", false, err
	}
	file, err := os.OpenFile(f.path(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, connector.MaxSecretBytes+1))
	if err != nil {
		return "", false, err
	}
	if len(raw) > connector.MaxSecretBytes {
		return "", false, errUnsafe
	}
	return connector.NewSecret(string(raw)).Digest(), true, nil
}

// Reference names the saved key to the tunnel client, which reads it itself.
func (f *File) Reference() (string, error) {
	stored, err := f.Stored()
	switch {
	case err != nil:
		return "", err
	case !stored:
		return "", errMissing
	}
	return "file:" + f.path(), nil
}

// Sweep removes what a Store that never ended left of its key: regular files of
// this user under exactly its names. A link is not followed and not removed. The
// caller is the only writer of the folder. An error says that a copy may be left
// and names neither the path nor the key.
func (f *File) Sweep() error {
	err := f.sweep()
	var at *fs.PathError
	if errors.As(err, &at) {
		return at.Err
	}
	return err
}

func (f *File) sweep() error {
	if err := f.prepare(); err != nil {
		return err
	}
	entries, err := os.ReadDir(f.root)
	removed := false
	for _, entry := range entries {
		if !temporaries.MatchString(entry.Name()) {
			continue
		}
		info, looked := entry.Info()
		if looked == nil && (!info.Mode().IsRegular() || !owned(info)) || errors.Is(looked, fs.ErrNotExist) {
			continue
		}
		if looked == nil {
			looked = os.Remove(filepath.Join(f.root, entry.Name()))
			removed = removed || looked == nil
		}
		err = cmp.Or(err, looked)
	}
	if removed {
		err = cmp.Or(err, f.synced(f.root))
	}
	return err
}

// Store replaces the key through a synced sibling. A failure before the rename
// is repo.CredentialKept. After one from the rename on the file is read back
// once: the key it held before is a kept one, and the new one is saved once the
// folder is synced. Over anything else it is unknown which key is saved.
func (f *File) Store(value connector.Secret) (err error) {
	unsure := false
	var temporary string
	defer func() {
		if temporary != "" {
			_ = os.Remove(temporary)
		}
		if err != nil && !unsure {
			err = fmt.Errorf("%w: %w", repo.CredentialKept, err)
		}
	}()
	if !value.Valid() {
		return errInvalid
	}
	if err = f.prepare(); err != nil {
		return err
	}
	if _, err = f.check(); err != nil {
		return err
	}
	// A copy that stays is tried again by the next look. It does not keep the
	// owner from replacing a key.
	_ = f.Sweep()
	before, held, unread := f.Digest()
	made, err := id.Random{}.New()
	if err != nil {
		return err
	}
	temporary = filepath.Join(f.root, "."+name+"."+made+".tmp")
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	if err = durable.Write(file, []byte(value.Reveal()), file.Sync); err != nil {
		return err
	}
	if err = f.commit(); err != nil {
		return err
	}
	// From here the file may have been replaced. A rename that fails is not
	// assumed to have changed nothing.
	if err = f.replace(temporary); err == nil {
		return nil
	}
	unsure = true
	switch now, stored, failed := f.Digest(); {
	case failed != nil:
	case stored && now == value.Digest():
		// Whoever put these bytes there is taken to have synced them: Store syncs
		// its own before the rename.
		if f.synced(f.root) == nil {
			return nil
		}
	case unread == nil && stored == held && now == before:
		unsure = false
	}
	return err
}

func (f *File) replace(temporary string) error {
	if err := f.rename(temporary, f.path()); err != nil {
		return err
	}
	if err := os.Chmod(f.path(), 0o600); err != nil {
		return err
	}
	return f.synced(f.root)
}
