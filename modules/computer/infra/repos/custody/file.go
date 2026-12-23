// Package custody keeps the private files of the connector's control plane:
// the key file and the single-use claims of app verifications, with the names,
// modes and checks the desktop wrote them with. No error carries the key.
package custody

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
)

const name = "control-plane-api-key"

var (
	errRoot    = errors.New("CONNECTOR_CREDENTIAL_ROOT_NOT_ABSOLUTE")
	errUnsafe  = errors.New("CONNECTOR_CREDENTIAL_UNSAFE")
	errInvalid = errors.New("CONNECTOR_CREDENTIAL_INVALID")
	errMissing = errors.New("CONNECTOR_CREDENTIAL_MISSING")
)

// File is the key file of one private folder.
type File struct {
	root string
	// commit is asked once the new bytes are durable beside the file, synced
	// once the replacement must be durable, and looked between the look at a
	// saved file and its open.
	commit func() error
	synced func(string) error
	looked func()
}

var _ repo.CredentialFile = (*File)(nil)

// Open names the folder of the key. Nothing is read or written yet.
func Open(root string) (*File, error) {
	if !filepath.IsAbs(root) {
		return nil, errRoot
	}
	return &File{root: filepath.Clean(root), commit: func() error { return nil }, synced: syncDirectory, looked: func() {}}, nil
}

func (f *File) path() string { return filepath.Join(f.root, name) }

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
	return ok && info.Mode().IsRegular() && owned(info) && held.Nlink == 1 && info.Mode().Perm()&0o077 == 0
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

// Store replaces the key through a synced sibling. A failure before the rename
// is repo.CredentialKept; from the rename on it is unknown which key is saved.
func (f *File) Store(value connector.Secret) (err error) {
	renaming := false
	var temporary string
	var file *os.File
	defer func() {
		if file != nil {
			_ = file.Close()
		}
		if temporary != "" {
			_ = os.Remove(temporary)
		}
		if err != nil && !renaming {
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
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return err
	}
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	temporary = filepath.Join(f.root, fmt.Sprintf(".%s.%x-%x-%x-%x-%x.tmp", name, id[:4], id[4:6], id[6:8], id[8:10], id[10:]))
	file, err = os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	if _, err = file.WriteString(value.Reveal()); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	err, file = file.Close(), nil
	if err != nil {
		return err
	}
	if err = f.commit(); err != nil {
		return err
	}
	// From here the file may have been replaced. A rename that fails is still
	// unknown rather than assumed to have changed nothing.
	renaming = true
	if err = os.Rename(temporary, f.path()); err != nil {
		return err
	}
	if err = os.Chmod(f.path(), 0o600); err != nil {
		return err
	}
	return f.synced(f.root)
}

func syncDirectory(root string) error {
	directory, err := os.OpenFile(root, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	err = directory.Sync()
	if closed := directory.Close(); err == nil {
		err = closed
	}
	return err
}
