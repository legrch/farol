package scratch

import (
	"encoding/binary"
	"unsafe"

	"golang.org/x/sys/unix"
)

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
