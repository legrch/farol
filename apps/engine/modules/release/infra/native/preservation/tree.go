//go:build darwin || linux

package preservation

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
)

type sourceTree struct {
	root    *os.File
	path    string
	entries []entry
	// Only the live profile has a transient mutation directory. Its
	// descriptor comes from the current Computer drain, never a request.
	mutation *os.File
}

// The entire source inventory, including the lock, is retained and compared.
// Only the exact empty directory lent by this owner is absent from the saved
// profile and its fingerprint. Nothing is removed from the original profile.
func (s sourceTree) transient() (int, error) {
	if s.mutation == nil {
		return -1, nil
	}
	held, err := descriptor.Stat(int(s.mutation.Fd()))
	if err != nil || !capacityParent(held, held) {
		return -1, errInventory
	}
	found := -1
	for i, item := range s.entries {
		if !descriptor.Same(held, item.stat) {
			continue
		}
		if i == 0 || found != -1 || !stableInventory(held, item.stat) || filepath.Join(s.path, item.path) != s.mutation.Name() ||
			i+1 < len(s.entries) && strings.HasPrefix(s.entries[i+1].path, item.path+"/") {
			return -1, errInventory
		}
		found = i
	}
	if found < 0 {
		return -1, errInventory
	}
	return found, nil
}

// transfer is the same traversal for copying and read-back. On any failure
// the caller keeps the incomplete private wrapper and no usable evidence.
func (s sourceTree) transfer(ctx context.Context, out *destination) (result string, err error) {
	if ctx == nil || ctx.Err() != nil || len(s.entries) == 0 {
		return "", errInventory
	}
	if out != nil {
		if len(out.saved) != 0 || out.parent == nil || out.ctx == nil || out.guard == nil {
			return "", errInventory
		}
		defer func() {
			err = errors.Join(err, out.close())
			if err != nil {
				result = ""
			}
		}()
	}
	omit, err := s.transient()
	if err != nil {
		return "", err
	}
	d := newDigest()
	index := 0
	buf := make([]byte, 1<<20)
	seen, err := walkInventory(ctx, s.root, s.path, &budget{}, func(chain []inventoryFrame, item entry) error {
		i := index
		if i >= len(s.entries) || !sameEntry(s.entries[i], item) {
			return errInventory
		}
		index++
		if i == omit {
			return nil
		}
		mode := uint32(item.stat.Mode)
		if mode&unix.S_IFMT == unix.S_IFDIR {
			if out != nil {
				if err := out.directory(item); err != nil {
					return err
				}
			}
			return d.directory(item.path, mode)
		}
		var parent int
		var name string
		if out != nil {
			var err error
			parent, name, err = out.parentOf(item.path)
			if err != nil {
				return err
			}
		}
		switch mode & unix.S_IFMT {
		case unix.S_IFLNK:
			if out != nil {
				made, err := writeLink(ctx, parent, name, item, out.check)
				if err != nil {
					return err
				}
				out.saved = append(out.saved, entry{path: item.path, stat: made, link: item.link})
			}
			return d.link(item.path, mode, item.link)
		case unix.S_IFREG:
			stream := func(w io.Writer) ([32]byte, error) { return readFile(ctx, chain, item, buf, w) }
			var sum [32]byte
			var err error
			if out == nil {
				sum, err = stream(nil)
			} else {
				var made unix.Stat_t
				made, sum, err = writeFile(ctx, parent, name, item, out.check, stream)
				if err == nil {
					out.saved = append(out.saved, entry{path: item.path, stat: made})
					if item.path == "farol-state/config.json" {
						out.settings = hex.EncodeToString(sum[:])
					}
				}
			}
			if err != nil {
				return err
			}
			return d.file(item.path, mode, sum)
		}
		return errInventory
	})
	if err != nil || !sameInventory(s.entries, seen) {
		return "", errors.Join(errInventory, err)
	}
	if out != nil {
		if err := out.finish(); err != nil {
			return "", err
		}
	}
	final, err := inventory(ctx, s.root, s.path, &budget{})
	if err != nil || !sameInventory(s.entries, final) || ctx.Err() != nil {
		return "", errors.Join(errInventory, err, ctx.Err())
	}
	if last, err := s.transient(); err != nil || last != omit {
		return "", errInventory
	}
	return d.finish(), nil
}
