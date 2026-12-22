package scratch

import (
	"encoding/binary"
	"unsafe"

	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

func (darwin) Empty(fd int) error {
	before, err := descriptor.Stat(fd)
	if err != nil {
		return profile.IOFailure(err)
	}
	if _, err := unix.Seek(fd, 0, 0); err != nil {
		return profile.IOFailure(err)
	}
	// Bound the inventory to four 4096-byte reads. Any entry beyond dot/dot-dot
	// refuses qualification. ReadDirent's Darwin library adapter uses temporary
	// directory streams internally; this resource retains and checks closes of
	// its ORIGINAL descriptor pins. No stream opens are lifetime replacements.
	var buf [4096]byte
	ended := false
	for i := 0; i < 4; i++ {
		n, err := unix.ReadDirent(fd, buf[:])
		if err != nil {
			return profile.IOFailure(err)
		}
		if n == 0 {
			ended = true
			break
		}
		if n < 0 || n > len(buf) {
			return fail(Unavailable)
		}
		if err := decode(buf[:n]); err != nil {
			return err
		}
	}
	if !ended {
		return fail(Unavailable)
	}
	after, err := descriptor.Stat(fd)
	if err != nil {
		return profile.IOFailure(err)
	}
	if !descriptor.Same(before, after) || before.Uid != after.Uid || before.Mode != after.Mode || before.Mtim != after.Mtim || before.Ctim != after.Ctim {
		return fail(Changed)
	}
	return nil
}

// Unlike ParseDirent's best-effort parser, truncated/zero/deleted/unknown
// records cannot become an empty observation. ReadDirent supplies Darwin dirent
// records in native byte order. Only well-formed dot and dot-dot are ignored.
func decode(buf []byte) error {
	const (
		ino  = int(unsafe.Offsetof(unix.Dirent{}.Ino))
		rec  = int(unsafe.Offsetof(unix.Dirent{}.Reclen))
		nam  = int(unsafe.Offsetof(unix.Dirent{}.Namlen))
		name = int(unsafe.Offsetof(unix.Dirent{}.Name))
	)
	for len(buf) != 0 {
		if len(buf) < name+1 {
			return fail(Unavailable)
		}
		size := int(binary.NativeEndian.Uint16(buf[rec : rec+2]))
		length := int(binary.NativeEndian.Uint16(buf[nam : nam+2]))
		if size < name+1 || size > len(buf) || length < 1 || length > 255 || name+length >= size || buf[name+length] != 0 || binary.NativeEndian.Uint64(buf[ino:ino+8]) == 0 {
			return fail(Unavailable)
		}
		entry := string(buf[name : name+length])
		if entry != "." && entry != ".." {
			return fail(NonEmpty)
		}
		buf = buf[size:]
	}
	return nil
}
