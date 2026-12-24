// Package receipt is the one owner of the private file of the connector's
// verification receipt, in the name, bytes and modes the desktop wrote. A start
// clears it. A drain of the authority and the desktop's own cleanup remove it
// with a certificate: the folder stays the same private one, and the file is
// read back absent before and after the folder is synced. Every look and every
// removal go by the held folder, so a folder put in its place is never touched.
package receipt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/receipt"
)

// File is the receipt of one launch folder. A process opens one for a folder, so
// that its lock is the file's only one.
type File struct {
	root string
	mu   sync.Mutex
	// unlink, sync and close are the calls whose failure a test makes.
	unlink func(folder int, name string) error
	sync   func(*os.File) error
	close  func(*os.File) error
}

var _ repo.VerificationReceipt = (*File)(nil)

// Open names the folder; nothing is touched until a method asks.
func Open(root string) (*File, error) {
	if !filepath.IsAbs(root) || strings.ContainsRune(root, 0) {
		return nil, domain.ErrRoot
	}
	return &File{root: filepath.Clean(root), sync: (*os.File).Sync, close: (*os.File).Close,
		unlink: func(folder int, name string) error { return unix.Unlinkat(folder, name, 0) }}, nil
}

// Read answers nil where there is no receipt. It creates and repairs nothing,
// and a file or folder that is not private is an error.
func (f *File) Read() (value *domain.Receipt, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	defer func() {
		if err != nil {
			value, err = nil, domain.Refused(err)
		}
	}()
	named, err := os.Lstat(f.root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !named.IsDir() || !owned(named) || named.Mode().Perm()&0o077 != 0 {
		return nil, domain.ErrUnsafe
	}
	folder, err := f.folder()
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.close(folder)) }()
	file, spelled, err := opened(folder)
	if err != nil || file == nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.close(file)) }()
	var read domain.Receipt
	if json.Unmarshal(spelled, &read) != nil || !read.Valid() {
		return nil, domain.ErrInvalid
	}
	return &read, nil
}

// Clear removes the receipt, whatever it reads as; none is no error. It
// certifies nothing, and removes only a private file.
func (f *File) Clear(context.Context) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// Once the receipt is gone no later failure can answer that nothing
	// happened.
	gone := false
	defer func() {
		if gone {
			err = domain.Doubtful(err)
		} else {
			err = domain.Refused(err)
		}
	}()
	if err = f.ensure(); err != nil {
		return err
	}
	folder, err := f.folder()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.close(folder)) }()
	var named unix.Stat_t
	err = unix.Fstatat(int(folder.Fd()), domain.Name, &named, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	if !private(&named) {
		return domain.ErrUnsafe
	}
	err = f.unlink(int(folder.Fd()), domain.Name)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	gone = true
	return f.sync(folder)
}

// Remove removes the receipt once and reads it back absent. Where none is, that
// is what it certifies. A receipt it cannot read stays and refuses.
func (f *File) Remove(_ context.Context, parentOperationID, effectID string) (removal journal.Removal, err error) {
	none := journal.Removal{}
	if !domain.Cleanup(parentOperationID, effectID) {
		return none, domain.ErrCleanup
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	// doubted says that the receipt may be gone: from the removal on, and after
	// a close that failed, nothing short of the whole certificate counts.
	doubted := false
	defer func() {
		switch {
		case err == nil:
		case doubted:
			removal, err = none, domain.Doubtful(err)
		default:
			removal, err = none, domain.Refused(err)
		}
	}()
	closing := func(file *os.File) {
		if closed := f.close(file); closed != nil {
			err, doubted = errors.Join(err, closed), true
		}
	}
	if err = f.ensure(); err != nil {
		return none, err
	}
	folder, err := f.folder()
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
		return none, domain.ErrMoved
	}
	file, prior, err := opened(folder)
	if err != nil {
		return none, err
	}
	// The receipt stays open until its name is gone, so that no other file can
	// take its identity.
	if file != nil {
		defer closing(file)
	}
	unlinked, err := f.clear(folder, file)
	doubted = unlinked || err == nil
	if err != nil {
		return none, err
	}
	absent := func() error {
		if !same() {
			return domain.ErrMoved
		}
		var left unix.Stat_t
		switch err := unix.Fstatat(int(folder.Fd()), domain.Name, &left, unix.AT_SYMLINK_NOFOLLOW); {
		case errors.Is(err, unix.ENOENT):
			return nil
		case err != nil:
			return err
		}
		return domain.ErrMoved
	}
	for _, step := range []func() error{absent, func() error { return f.sync(folder) }, absent} {
		if err = step(); err != nil {
			return none, err
		}
	}
	stat, ok := original.Sys().(*syscall.Stat_t)
	if !ok {
		return none, domain.ErrMoved
	}
	removal = journal.Removal{ParentOperationID: parentOperationID, EffectID: effectID,
		RootDevice: strconv.FormatUint(uint64(stat.Dev), 10), RootInode: strconv.FormatUint(uint64(stat.Ino), 10)}
	if prior != nil {
		sum := sha256.Sum256(prior)
		removal.Prior = hex.EncodeToString(sum[:])
	}
	return removal, nil
}

// folder opens the launch folder itself.
func (f *File) folder() (*os.File, error) {
	return os.OpenFile(f.root, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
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
		return domain.ErrUnsafe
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

// opened opens the receipt of the held folder and answers it as it is hashed;
// both are nil where there is none. The caller closes the file.
func opened(folder *os.File) (*os.File, []byte, error) {
	descriptor, err := unix.Openat(int(folder.Fd()), domain.Name,
		unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	file := os.NewFile(uintptr(descriptor), domain.Name)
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
		return nil, domain.ErrUnsafe
	}
	if stat.Size < 1 || stat.Size > domain.Limit {
		return nil, domain.ErrInvalid
	}
	text, err := io.ReadAll(io.LimitReader(file, domain.Limit+1))
	if err != nil {
		return nil, err
	}
	spelled, ok := connector.ReceiptText(text)
	if !ok || len(text) > domain.Limit {
		return nil, domain.ErrInvalid
	}
	return spelled, nil
}

// clear unlinks the receipt that was read, by the held folder, syncs it and
// says whether it unlinked. A name that holds anything else is left alone.
func (f *File) clear(folder, file *os.File) (bool, error) {
	var named unix.Stat_t
	err := unix.Fstatat(int(folder.Fd()), domain.Name, &named, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) && file == nil {
		return false, nil
	}
	if err != nil {
		return false, errors.Join(domain.ErrMoved, err)
	}
	if file == nil {
		return false, domain.ErrMoved
	}
	if !private(&named) {
		return false, domain.ErrUnsafe
	}
	var held unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &held); err != nil {
		return false, err
	}
	if held.Dev != named.Dev || held.Ino != named.Ino {
		return false, domain.ErrMoved
	}
	if err := f.unlink(int(folder.Fd()), domain.Name); err != nil {
		return false, err
	}
	return true, f.sync(folder)
}
