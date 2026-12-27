//go:build darwin || linux

package updater

import (
	"context"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// checkLocalPaths checks the physical relationships before capture. The caller
// must retain its exclusions and revalidate the objects at each effect.
func checkLocalPaths(ctx context.Context, profile, slot, archive, metadata string, app, private, recovery *os.File) error {
	if ctx == nil || app == nil || private == nil || recovery == nil {
		return fail(false)
	}
	if err := ctx.Err(); err != nil {
		return fail(false, err)
	}
	paths := []string{profile, slot, app.Name(), private.Name(), recovery.Name(), archive, metadata}
	chains := make([][]unix.Stat_t, len(paths))
	for i, path := range paths {
		if !filepath.IsAbs(path) || path == "/" || filepath.Clean(path) != path {
			return fail(false)
		}
		for p := path; ; p = filepath.Dir(p) {
			if err := ctx.Err(); err != nil {
				return fail(false, err)
			}
			var st unix.Stat_t
			if unix.Lstat(p, &st) != nil {
				return fail(false)
			}
			kind := uint32(st.Mode) & unix.S_IFMT
			if p == path && i >= 5 {
				if kind != unix.S_IFREG {
					return fail(false)
				}
			} else if kind != unix.S_IFDIR {
				return fail(false)
			}
			chains[i] = append(chains[i], st)
			if p == "/" {
				break
			}
		}
	}
	for i, f := range []*os.File{app, private, recovery} {
		held, err := descriptor.Stat(int(f.Fd()))
		if err != nil || !descriptor.Same(held, chains[i+2][0]) || held.Mode != chains[i+2][0].Mode || held.Uid != chains[i+2][0].Uid {
			return fail(false)
		}
		if i > 0 && !descriptor.Private(held, unix.S_IFDIR, 0700, uint32(os.Geteuid())) {
			return coded(delivery.RecoveryParentUnsafe)
		}
	}
	// An inode comparison, rather than a string prefix, detects aliases on
	// case-insensitive filesystems as well as physically shared ancestors.
	for i := 0; i < 5; i++ {
		for j := 0; j < len(paths); j++ {
			if i == j {
				continue
			}
			for _, ancestor := range chains[j] {
				if descriptor.Same(chains[i][0], ancestor) {
					return coded(delivery.ResourceOverlap)
				}
			}
		}
	}
	if descriptor.Same(chains[5][0], chains[6][0]) {
		return coded(delivery.ResourceOverlap)
	}
	if err := ctx.Err(); err != nil {
		return fail(false, err)
	}
	return nil
}
