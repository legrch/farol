// Package receipt is the connector verification receipt's file, in the name,
// bytes and modes of the TypeScript owner that shares it, and the digests of the
// proof that it was cleared.
package receipt

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/modules/computer/domain/receipt"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
)

// Repo holds only the path: nothing is touched until a method asks.
type Repo struct {
	root        string
	sync, close func(int) error
}

var _ repo.Receipt = (*Repo)(nil)

// New takes the launch root.
func New(root string) (*Repo, error) {
	if !filepath.IsAbs(root) || strings.ContainsRune(root, 0) {
		return nil, domain.ErrRoot
	}
	return &Repo{root: root, sync: unix.Fsync, close: unix.Close}, nil
}

func kind(info unix.Stat_t) uint32 { return uint32(info.Mode) & unix.S_IFMT }

func mine(info unix.Stat_t) bool { return int(info.Uid) == os.Geteuid() }

func private(info unix.Stat_t) bool {
	return kind(info) == unix.S_IFREG && info.Nlink == 1 && mine(info) && uint32(info.Mode)&0o077 == 0
}

// open answers a descriptor of the root itself.
func (r *Repo) open() (int, error) {
	return unix.Open(r.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
}

// ensure makes the root. One of this user's that others can reach is narrowed;
// anything else is refused.
func (r *Repo) ensure() error {
	if err := os.MkdirAll(r.root, 0o700); err != nil {
		return err
	}
	var info unix.Stat_t
	if err := unix.Lstat(r.root, &info); err != nil {
		return err
	}
	if kind(info) != unix.S_IFDIR || !mine(info) {
		return domain.ErrUnsafe
	}
	if uint32(info.Mode)&0o077 != 0 {
		return os.Chmod(r.root, 0o700)
	}
	return nil
}

func (r *Repo) Read() (*domain.Receipt, error) {
	var root unix.Stat_t
	if err := unix.Lstat(r.root, &root); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil, nil
		}
		return nil, err
	}
	if kind(root) != unix.S_IFDIR || !mine(root) || uint32(root.Mode)&0o077 != 0 {
		return nil, domain.ErrUnsafe
	}
	dir, err := r.open()
	if err != nil {
		return nil, err
	}
	value, err := readIn(dir)
	if err = errors.Join(err, unix.Close(dir)); err != nil {
		return nil, err
	}
	return value, nil
}

// readIn reads the receipt of an open root, and nil when it has none.
func readIn(dir int) (*domain.Receipt, error) {
	fd, err := unix.Openat(dir, domain.Name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), domain.Name)
	value, err := read(file, fd)
	if err = errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	return value, nil
}

func read(file *os.File, fd int) (*domain.Receipt, error) {
	info, err := descriptor.Stat(fd)
	if err != nil {
		return nil, err
	}
	if !private(info) {
		return nil, domain.ErrUnsafe
	}
	if info.Size < 1 || info.Size > domain.Limit {
		return nil, domain.ErrInvalid
	}
	raw, err := limit.Read(file, domain.Limit)
	if errors.Is(err, limit.ErrTooLarge) {
		return nil, domain.ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	value, ok := decode(raw)
	if !ok {
		return nil, domain.ErrInvalid
	}
	return &value, nil
}

func (r *Repo) Clear() error {
	if err := r.ensure(); err != nil {
		return err
	}
	dir, err := r.open()
	if err != nil {
		return err
	}
	removed, err := r.clearIn(dir)
	err = errors.Join(err, r.close(dir))
	// Once the receipt is gone no later failure can answer that nothing
	// happened.
	if removed {
		return domain.Doubtful(err)
	}
	return err
}

// clearIn removes the private receipt file of an open root, if it has one, and
// says whether it did.
func (r *Repo) clearIn(dir int) (bool, error) {
	var info unix.Stat_t
	if err := unix.Fstatat(dir, domain.Name, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !private(info) {
		return false, domain.ErrUnsafe
	}
	if err := unix.Unlinkat(dir, domain.Name, 0); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return true, domain.Doubtful(r.sync(dir))
}

// heldRoot is the root directory a cleanup is proven in.
type heldRoot struct {
	repo     *Repo
	fd       int
	original unix.Stat_t
}

func (r *Repo) Hold() (repo.ReceiptRoot, error) {
	if err := r.ensure(); err != nil {
		return nil, err
	}
	fd, err := r.open()
	if err != nil {
		return nil, err
	}
	original, err := descriptor.Stat(fd)
	if err != nil {
		return nil, errors.Join(err, unix.Close(fd))
	}
	return &heldRoot{repo: r, fd: fd, original: original}, nil
}

func (h *heldRoot) Identity() (string, string) {
	return strconv.FormatUint(uint64(h.original.Dev), 10), strconv.FormatUint(h.original.Ino, 10)
}

func (h *heldRoot) Same() bool {
	var named unix.Stat_t
	current, err := descriptor.Stat(h.fd)
	if err != nil || unix.Lstat(h.repo.root, &named) != nil {
		return false
	}
	for _, info := range []unix.Stat_t{h.original, current, named} {
		if !descriptor.Same(info, h.original) || kind(info) != unix.S_IFDIR || uint32(info.Mode)&0o777 != 0o700 || !mine(info) {
			return false
		}
	}
	return true
}

func (h *heldRoot) Read() (*domain.Receipt, error) { return readIn(h.fd) }

func (h *heldRoot) Clear() error {
	_, err := h.repo.clearIn(h.fd)
	return err
}

func (h *heldRoot) Sync() error { return h.repo.sync(h.fd) }

func (h *heldRoot) Release() error { return unix.Close(h.fd) }
