package shell

import (
	"context"
	"os"
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"golang.org/x/sys/unix"
)

// newScratch allocates only in the compiler's fixed scratch class. The
// process producer subsequently opens and retains the exact directory
// identity without following links, verifies the canonical APFS path and
// seals it into the reservation. Root exit alone never authorizes
// cleanup. Only the assigned cache directories can be reclaimed after the
// supervisor and original group settle. The scratch itself remains.
func newScratch(ctx context.Context) (Scratch, error) {
	return scratchIn(ctx, "/private/tmp")
}

func scratchIn(ctx context.Context, parent string) (Scratch, error) {
	if ctx == nil || ctx.Err() != nil {
		return Scratch{}, ErrUnavailable
	}
	path, err := os.MkdirTemp(parent, "farol-shell-")
	if err != nil {
		return Scratch{}, ErrUnavailable
	}
	var metadata unix.Stat_t
	if unix.Lstat(path, &metadata) != nil || metadata.Mode&unix.S_IFMT != unix.S_IFDIR ||
		metadata.Mode&07777 != 0700 || metadata.Uid != uint32(os.Geteuid()) || metadata.Ino == 0 || ctx.Err() != nil {
		return Scratch{}, ErrUnavailable
	}
	return Scratch{
		Path: path,
		Identity: authority.RootIdentity{
			Device: strconv.FormatUint(uint64(metadata.Dev), 10),
			Inode:  strconv.FormatUint(uint64(metadata.Ino), 10),
		},
	}, nil
}

// Reopen the original private directory, never a replacement or a link.
// Failures leave residue and cannot change the command's result.
func (s Scratch) releaseCaches(environment []string) {
	fd, err := unix.Open(s.Path, directoryFlags, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&07777 != 0700 ||
		strconv.FormatUint(uint64(st.Dev), 10) != s.Identity.Device || strconv.FormatUint(uint64(st.Ino), 10) != s.Identity.Inode {
		return
	}
	for key, name := range map[string]string{
		"GOCACHE":          "go-build",
		"GOMODCACHE":       "go-mod",
		"npm_config_cache": "npm",
	} {
		if slices.Contains(environment, key+"="+s.Path+"/"+name) {
			removeCache(fd, name, uint64(st.Dev))
		}
	}
}

const directoryFlags = unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW

// Every descent is relative to an open directory. Go makes extracted module
// trees read-only. Make the directories writable for unlink, never chmod a
// file that could also be linked outside scratch.
func removeCache(parent int, name string, device uint64) {
	fd, err := unix.Openat(parent, name, directoryFlags, 0)
	if err != nil {
		return
	}
	dir := os.NewFile(uintptr(fd), name)
	defer dir.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || uint64(st.Dev) != device || st.Uid != uint32(os.Geteuid()) || dir.Chmod(0700) != nil {
		return
	}
	for {
		names, err := dir.Readdirnames(128)
		for _, child := range names {
			var entry unix.Stat_t
			if unix.Fstatat(fd, child, &entry, unix.AT_SYMLINK_NOFOLLOW) != nil {
				continue
			}
			if entry.Mode&unix.S_IFMT == unix.S_IFDIR {
				removeCache(fd, child, device)
			} else {
				_ = unix.Unlinkat(fd, child, 0)
			}
		}
		if err != nil {
			break
		}
	}
	_ = unix.Unlinkat(parent, name, unix.AT_REMOVEDIR)
}
