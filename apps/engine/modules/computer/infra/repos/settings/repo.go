// Package settings keeps config.json, the owner's settings document, as the
// desktop kept it: one private file of a bounded size, replaced whole through a
// synced sibling. It never treats an older preview's settings as a first run.
// Beside it is resume-held, the mark of access that was taken away and may not
// be saved.
package settings

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/durable"
)

const (
	name    = "config.json"
	legacy  = "product-settings.json"
	maximum = 256 * 1024
)

var errRoot = errors.New("SETTINGS_STATE_ROOT_NOT_ABSOLUTE")

// Repo is the store of one state folder.
type Repo struct {
	root string
	// unknown latches after a conditional publication whose outcome is unknown:
	// bytes that can be seen do not settle it.
	unknown   atomic.Bool
	afterRead func() // tests may change the document before the final stats
}

var _ repoport.Documents = (*Repo)(nil)

// Open names the state folder. Nothing is read or written yet.
func Open(root string) (*Repo, error) {
	if !filepath.IsAbs(root) {
		return nil, errRoot
	}
	return &Repo{root: filepath.Clean(root)}, nil
}

// FenceDocument refuses every later write.
func (f *Repo) FenceDocument() {
	f.unknown.Store(true)
}

func (f *Repo) path() string {
	return filepath.Join(f.root, name)
}

func stat(info os.FileInfo) *syscall.Stat_t {
	held, _ := info.Sys().(*syscall.Stat_t)
	return held
}

func owned(info os.FileInfo) bool {
	held := stat(info)
	return held != nil && int(held.Uid) == os.Geteuid()
}

// permissions are the mode bits with set-ID and sticky.
func permissions(info os.FileInfo) uint32 {
	return uint32(stat(info).Mode) & 0o7777
}

// private is a regular file with one name that only its owner can reach.
func private(info os.FileInfo) bool {
	held := stat(info)
	return held != nil && descriptor.Plain(unix.Stat_t{
		Mode:  held.Mode,
		Uid:   held.Uid,
		Nlink: held.Nlink,
	})
}

// prepare makes the state folder private and refuses an older preview's file.
func (f *Repo) prepare() error {
	err := durable.Private(f.root)
	if errors.Is(err, durable.ErrForeign) {
		return domain.ErrSettingsUnsafe
	}
	if err != nil {
		return err
	}
	return f.current()
}

// current refuses to run beside the settings of an older preview: there is no
// second reader, reset or migration of them.
func (f *Repo) current() error {
	_, err := os.Lstat(filepath.Join(f.root, legacy))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	}
	return domain.ErrSettingsRename
}
