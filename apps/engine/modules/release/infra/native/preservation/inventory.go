//go:build darwin || linux

package preservation

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

const (
	inventoryEntries          = 100000
	inventoryFileBytes        = 512 * 1024 * 1024
	inventoryTotalBytes int64 = 16 * 1024 * 1024 * 1024
	inventoryDepth            = 128
	inventoryPathBytes        = 4096
)

var errInventory = errors.New("preservation inventory unavailable")

type budget struct {
	entries int
	bytes   int64
}
type entry struct {
	path string
	stat unix.Stat_t
	link []byte
}
type inventoryFrame struct {
	file   *os.File
	parent int
	name   string
	stat   unix.Stat_t
	stable bool
}

func stableInventory(a, b unix.Stat_t) bool { return descriptor.Stable(a, b) && a.Gid == b.Gid }

func checkInventoryFrames(ctx context.Context, frames []inventoryFrame) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, f := range frames {
		current, err := descriptor.Stat(int(f.file.Fd()))
		if err != nil || !descriptor.Same(current, f.stat) || (f.stable && !stableInventory(current, f.stat)) {
			return errInventory
		}
		if f.parent >= 0 {
			var named unix.Stat_t
			if unix.Fstatat(f.parent, f.name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(named, current) || (f.stable && !stableInventory(named, f.stat)) {
				return errInventory
			}
		}
	}
	return nil
}

// inventory observes metadata only. root remains borrowed; path components and
// descendants are opened without following links and kept pinned while in use.
func inventory(ctx context.Context, root *os.File, absolute string, limits *budget) ([]entry, error) {
	return walkInventory(ctx, root, absolute, limits, nil)
}

// A visitor borrows the entire open chain. Never reopen an entry from an
// absolute or slash-separated path after its metadata was checked.
type visitor func(chain []inventoryFrame, item entry) error

func walkInventory(ctx context.Context, root *os.File, absolute string, limits *budget, visit visitor) ([]entry, error) {
	if ctx == nil || root == nil || limits == nil || limits.entries < 0 || limits.entries > inventoryEntries ||
		limits.bytes < 0 || limits.bytes > inventoryTotalBytes || !filepath.IsAbs(absolute) || absolute == "/" ||
		filepath.Clean(absolute) != absolute || len(absolute) > inventoryPathBytes || strings.IndexByte(absolute, 0) >= 0 ||
		!utf8.ValidString(absolute) || strings.ContainsRune(absolute, '\ufffd') {
		return nil, errInventory
	}
	parts := strings.Split(strings.TrimPrefix(absolute, "/"), "/")
	if len(parts)+1 > inventoryDepth {
		return nil, errInventory
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errInventory
	}
	frames := []inventoryFrame{{file: os.NewFile(uintptr(fd), "/"), parent: -1}}
	defer func() {
		for i := len(frames) - 1; i >= 0; i-- {
			_ = frames[i].file.Close()
		}
	}()
	frames[0].stat, err = descriptor.Stat(fd)
	if err != nil {
		return nil, errInventory
	}
	for _, part := range parts {
		if err = checkInventoryFrames(ctx, frames); err != nil {
			return nil, err
		}
		parent := int(frames[len(frames)-1].file.Fd())
		next, e := unix.Openat(parent, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if e != nil {
			return nil, errInventory
		}
		f := os.NewFile(uintptr(next), part)
		st, e := descriptor.Stat(next)
		if e != nil {
			_ = f.Close()
			return nil, errInventory
		}
		frames = append(frames, inventoryFrame{file: f, parent: parent, name: part, stat: st})
	}
	last := &frames[len(frames)-1]
	borrowed, err := descriptor.Stat(int(root.Fd()))
	if err != nil || !stableInventory(borrowed, last.stat) || borrowed.Uid != uint32(os.Getuid()) || borrowed.Mode&unix.S_IFMT != unix.S_IFDIR {
		return nil, errInventory
	}
	last.stable = true
	var result []entry
	record := func(chain []inventoryFrame, item entry) error {
		if visit != nil {
			if err := visit(chain, item); err != nil {
				return err
			}
		}
		result = append(result, item)
		return nil
	}
	var walk func([]inventoryFrame, string, string, int) error
	walk = func(chain []inventoryFrame, relative, full string, depth int) error {
		if depth > inventoryDepth {
			return errInventory
		}
		if e := checkInventoryFrames(ctx, chain); e != nil {
			return e
		}
		current := chain[len(chain)-1]
		if err := record(chain, entry{path: relative, stat: current.stat}); err != nil {
			return err
		}
		dup, e := unix.Openat(int(current.file.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if e != nil {
			return errInventory
		}
		dir := os.NewFile(uintptr(dup), "inventory")
		var names []string
		for {
			if e = ctx.Err(); e != nil {
				_ = dir.Close()
				return e
			}
			batch, readErr := dir.Readdirnames(32)
			for _, name := range batch {
				limits.entries++
				if limits.entries > inventoryEntries || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") || !utf8.ValidString(name) || strings.ContainsRune(name, '\ufffd') {
					_ = dir.Close()
					return errInventory
				}
				names = append(names, name)
			}
			if readErr != nil {
				if errors.Is(readErr, io.EOF) {
					break
				}
				_ = dir.Close()
				return errInventory
			}
		}
		if dir.Close() != nil {
			return errInventory
		}
		sortNames(names)
		for _, name := range names {
			if e = checkInventoryFrames(ctx, chain); e != nil {
				return e
			}
			path := filepath.Join(full, name)
			if len(path) > inventoryPathBytes {
				return errInventory
			}
			child := name
			if relative != "" {
				child = relative + "/" + name
			}
			parent := int(current.file.Fd())
			var st unix.Stat_t
			if unix.Fstatat(parent, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Uid != uint32(os.Getuid()) {
				return errInventory
			}
			switch st.Mode & unix.S_IFMT {
			case unix.S_IFDIR:
				childFD, openErr := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
				if openErr != nil {
					return errInventory
				}
				childFile := os.NewFile(uintptr(childFD), name)
				observed, statErr := descriptor.Stat(childFD)
				if statErr != nil || !stableInventory(st, observed) {
					_ = childFile.Close()
					return errInventory
				}
				next := append(chain, inventoryFrame{file: childFile, parent: parent, name: name, stat: st, stable: true})
				e = walk(next, child, path, depth+1)
				closeErr := childFile.Close()
				if e != nil {
					return e
				}
				if closeErr != nil {
					return errInventory
				}
			case unix.S_IFLNK:
				buf := make([]byte, inventoryPathBytes+1)
				n, readErr := unix.Readlinkat(parent, name, buf)
				var after unix.Stat_t
				if readErr != nil || n <= 0 || n > inventoryPathBytes || unix.Fstatat(parent, name, &after, unix.AT_SYMLINK_NOFOLLOW) != nil || !stableInventory(st, after) {
					return errInventory
				}
				if err := record(chain, entry{path: child, stat: st, link: append([]byte(nil), buf[:n]...)}); err != nil {
					return err
				}
			case unix.S_IFREG:
				if st.Nlink != 1 || st.Size < 0 || st.Size > inventoryFileBytes || limits.bytes < 0 || st.Size > inventoryTotalBytes-limits.bytes {
					return errInventory
				}
				limits.bytes += st.Size
				if err := record(chain, entry{path: child, stat: st}); err != nil {
					return err
				}
			default:
				return errInventory
			}
		}
		return checkInventoryFrames(ctx, chain)
	}
	if err = walk(frames, "", absolute, 0); err != nil {
		return nil, err
	}
	return result, nil
}

func sameEntry(a, b entry) bool {
	return a.path == b.path && stableInventory(a.stat, b.stat) && bytes.Equal(a.link, b.link)
}

func sameInventory(a, b []entry) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameEntry(a[i], b[i]) {
			return false
		}
	}
	return true
}
