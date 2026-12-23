// Package receipt removes the private file of the connector's verification
// receipt for an original stop, with the checks the desktop made: the folder
// stays the same private one, and the file is read back absent before and after
// the folder is synced.
package receipt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
)

const (
	// name of the receipt in the folder of the connector's launch.
	name  = "connector-verification-receipt.json"
	bound = 16 * 1024
)

var identity = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

var (
	errRoot        = errors.New("the launch folder of the verification receipt is not absolute")
	errIdentity    = errors.New("the removal of the verification receipt has no identity")
	errUnsafe      = errors.New("the verification receipt or its folder is not private")
	errInvalid     = errors.New("the verification receipt does not read as one")
	errUnconfirmed = errors.New("the verification receipt is not confirmed removed")
)

// File is the receipt of one launch folder.
type File struct {
	root   string
	remove func(string) error
}

var _ repo.VerificationReceipt = (*File)(nil)

// Open names the folder; nothing is read.
func Open(root string) (*File, error) {
	if !filepath.IsAbs(root) {
		return nil, errRoot
	}
	return &File{root: filepath.Clean(root), remove: os.Remove}, nil
}

// Remove removes the receipt once. Where none is, that is what it certifies.
func (f *File) Remove(_ context.Context, parentOperationID, effectID string) (journal.Removal, error) {
	none := journal.Removal{}
	if !identity.MatchString(parentOperationID) || !identity.MatchString(effectID) {
		return none, errIdentity
	}
	if err := f.ensure(); err != nil {
		return none, err
	}
	folder, err := os.OpenFile(f.root, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return none, err
	}
	defer folder.Close()
	original, err := folder.Stat()
	if err != nil {
		return none, err
	}
	same := func() bool {
		named, err := os.Lstat(f.root)
		if err != nil {
			return false
		}
		held, err := folder.Stat()
		return err == nil && named.IsDir() && os.SameFile(named, original) && os.SameFile(held, original) &&
			original.Mode().Perm() == 0o700 && named.Mode().Perm() == 0o700 && owned(original) && owned(named)
	}
	if !same() {
		return none, errUnconfirmed
	}
	prior, err := f.read()
	if err != nil {
		return none, err
	}
	if err = f.clear(); err != nil {
		return none, err
	}
	absent := func() error {
		if !same() {
			return errUnconfirmed
		}
		left, err := f.read()
		if err != nil {
			return err
		}
		if left != nil {
			return errUnconfirmed
		}
		return nil
	}
	if err = absent(); err != nil {
		return none, err
	}
	if err = folder.Sync(); err != nil {
		return none, err
	}
	if err = absent(); err != nil {
		return none, err
	}
	stat, ok := original.Sys().(*syscall.Stat_t)
	if !ok {
		return none, errUnconfirmed
	}
	removal := journal.Removal{ParentOperationID: parentOperationID, EffectID: effectID,
		RootDevice: strconv.FormatUint(uint64(stat.Dev), 10), RootInode: strconv.FormatUint(uint64(stat.Ino), 10)}
	if prior != nil {
		sum := sha256.Sum256(prior)
		removal.Prior = hex.EncodeToString(sum[:])
	}
	return removal, nil
}

func owned(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid()
}

// ensure makes the private folder, and closes one that others could read.
func (f *File) ensure() error {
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

func private(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && stat.Nlink == 1 && owned(info) && info.Mode().Perm()&0o077 == 0
}

// read is the receipt as it is hashed, nil where there is none.
func (f *File) read() ([]byte, error) {
	file, err := os.OpenFile(filepath.Join(f.root, name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !private(info) {
		return nil, errUnsafe
	}
	if info.Size() < 1 || info.Size() > bound {
		return nil, errInvalid
	}
	text, err := io.ReadAll(io.LimitReader(file, bound+1))
	if err != nil {
		return nil, err
	}
	spelled, ok := connector.ReceiptText(text)
	if !ok || len(text) > bound {
		return nil, errInvalid
	}
	return spelled, nil
}

// clear unlinks a private receipt and syncs its folder.
func (f *File) clear() error {
	target := filepath.Join(f.root, name)
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !private(info) {
		return errUnsafe
	}
	if err = f.remove(target); err != nil {
		return err
	}
	folder, err := os.OpenFile(f.root, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	return errors.Join(folder.Sync(), folder.Close())
}
