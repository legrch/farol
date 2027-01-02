package mutation

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/legrch/farol/pkg/profile"
)

// Root is a physical storage binding from trusted composition, not a request,
// workspace approval, restored task or path discovered from old state.
type Root struct {
	Path     string
	Device   uint64
	Inode    uint64
	OwnerUID uint32
}

// RootOf maps the computer profile root the start verified to the mutation root.
func RootOf(computer profile.Root) Root {
	return Root{
		Path:     computer.Path,
		Device:   computer.Device,
		Inode:    computer.Inode,
		OwnerUID: computer.OwnerUID,
	}
}

func validRoot(r Root) bool {
	return filepath.IsAbs(r.Path) && r.Path != "/" && len(r.Path) <= 4096 && filepath.Clean(r.Path) == r.Path && !strings.ContainsAny(r.Path, "\x00\r\n") && r.Device != 0 && r.Inode != 0
}
func New(ctx context.Context, root Root) (*Repo, error) {
	if ctx == nil || ctx.Err() != nil || !validRoot(root) {
		return nil, unavailable()
	}
	disk, err := openNative(ctx, root)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		_ = disk.close()
		return nil, unavailable()
	}
	return newRepository(disk), nil
}
