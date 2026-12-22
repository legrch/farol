package scratch

import (
	"bytes"
	"encoding/binary"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Unlike ParseDirent's best-effort parser, truncated/zero/deleted/unknown
// records cannot become an empty observation, as on Darwin. getdents64 supplies
// records in native byte order with no name length: the name ends at the first
// NUL inside its own record, and a record without one is refused. Only
// well-formed dot and dot-dot are ignored.
func decode(buf []byte) error {
	const (
		ino  = int(unsafe.Offsetof(unix.Dirent{}.Ino))
		rec  = int(unsafe.Offsetof(unix.Dirent{}.Reclen))
		name = int(unsafe.Offsetof(unix.Dirent{}.Name))
	)
	for len(buf) != 0 {
		if len(buf) < name+1 {
			return fail(Unavailable)
		}
		size := int(binary.NativeEndian.Uint16(buf[rec : rec+2]))
		if size < name+1 || size > len(buf) || binary.NativeEndian.Uint64(buf[ino:ino+8]) == 0 {
			return fail(Unavailable)
		}
		length := bytes.IndexByte(buf[name:size], 0)
		if length < 1 || length > 255 {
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
