// Package receipt removes the private file of the connector's verification
// receipt, for an original stop with the checks the desktop made: the folder
// stays the same private one, and the file is read back absent before and after
// the folder is synced. A start clears it without that certificate. Every look
// and the removal go by the held folder, so a folder put in its place is never
// touched.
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

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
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
	root string
	// unlink and close are the two calls whose failure a test makes.
	unlink func(folder int, name string) error
	close  func(*os.File) error
}

var (
	_ repo.VerificationReceipt = (*File)(nil)
	_ capability.StartReceipts = (*File)(nil)
)

// Open names the folder; nothing is read.
func Open(root string) (*File, error) {
	if !filepath.IsAbs(root) {
		return nil, errRoot
	}
	return &File{root: filepath.Clean(root), close: (*os.File).Close,
		unlink: func(folder int, name string) error { return unix.Unlinkat(folder, name, 0) }}, nil
}

// Remove removes the receipt once. Where none is, that is what it certifies.
func (f *File) Remove(_ context.Context, parentOperationID, effectID string) (removal journal.Removal, err error) {
	none := journal.Removal{}
	if !identity.MatchString(parentOperationID) || !identity.MatchString(effectID) {
		return none, errIdentity
	}
	if err = f.ensure(); err != nil {
		return none, err
	}
	// A close that fails leaves the removal uncertified.
	closing := func(file *os.File) {
		if closed := f.close(file); closed != nil {
			removal, err = journal.Removal{}, errors.Join(err, closed)
		}
	}
	folder, err := os.OpenFile(f.root, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return none, err
	}
	defer closing(folder)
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
	file, prior, err := read(folder)
	if err != nil {
		return none, err
	}
	// The receipt stays open until its name is gone, so that no other file can
	// take its identity.
	if file != nil {
		defer closing(file)
	}
	if err = f.clear(folder, file); err != nil {
		return none, err
	}
	absent := func() error {
		if !same() {
			return errUnconfirmed
		}
		var left unix.Stat_t
		switch err := unix.Fstatat(int(folder.Fd()), name, &left, unix.AT_SYMLINK_NOFOLLOW); {
		case errors.Is(err, unix.ENOENT):
			return nil
		case err != nil:
			return err
		}
		return errUnconfirmed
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
	removal = journal.Removal{ParentOperationID: parentOperationID, EffectID: effectID,
		RootDevice: strconv.FormatUint(uint64(stat.Dev), 10), RootInode: strconv.FormatUint(uint64(stat.Ino), 10)}
	if prior != nil {
		sum := sha256.Sum256(prior)
		removal.Prior = hex.EncodeToString(sum[:])
	}
	return removal, nil
}

// Clear removes the receipt before a new launch, whatever it reads as; none is
// no error. It certifies nothing, and removes only a private file.
func (f *File) Clear(context.Context) (err error) {
	if err = f.ensure(); err != nil {
		return err
	}
	folder, err := os.OpenFile(f.root, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.close(folder)) }()
	var named unix.Stat_t
	err = unix.Fstatat(int(folder.Fd()), name, &named, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	if !private(&named) {
		return errUnsafe
	}
	if err = f.unlink(int(folder.Fd()), name); err != nil {
		return err
	}
	return folder.Sync()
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

// private reports a regular file of this user alone with one name.
func private(stat *unix.Stat_t) bool {
	return uint32(stat.Mode)&unix.S_IFMT == unix.S_IFREG && uint64(stat.Nlink) == 1 &&
		int(stat.Uid) == os.Geteuid() && uint32(stat.Mode)&0o077 == 0
}

// read opens the receipt of the held folder and answers it as it is hashed;
// both are nil where there is none. The caller closes the file.
func read(folder *os.File) (*os.File, []byte, error) {
	descriptor, err := unix.Openat(int(folder.Fd()), name,
		unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	file := os.NewFile(uintptr(descriptor), name)
	spelled, err := spell(file)
	if err != nil {
		return nil, nil, errors.Join(err, file.Close())
	}
	return file, spelled, nil
}

func spell(file *os.File) ([]byte, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		return nil, err
	}
	if !private(&stat) {
		return nil, errUnsafe
	}
	if stat.Size < 1 || stat.Size > bound {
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

// clear unlinks the receipt that was read, by the held folder, and syncs it.
// A name that holds anything else is left alone.
func (f *File) clear(folder, file *os.File) error {
	var named unix.Stat_t
	err := unix.Fstatat(int(folder.Fd()), name, &named, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) && file == nil {
		return nil
	}
	if err != nil {
		return errors.Join(errUnconfirmed, err)
	}
	if file == nil {
		return errUnconfirmed
	}
	if !private(&named) {
		return errUnsafe
	}
	var held unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &held); err != nil {
		return err
	}
	if held.Dev != named.Dev || held.Ino != named.Ino {
		return errUnconfirmed
	}
	if err := f.unlink(int(folder.Fd()), name); err != nil {
		return err
	}
	return folder.Sync()
}
