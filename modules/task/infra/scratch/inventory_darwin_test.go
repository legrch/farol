//go:build darwin

package scratch

import (
	"encoding/binary"
	"errors"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// CPU-only decoder checks, despite co-location with the Darwin fixture authoring.
// All buffers are synthetic. This test performs no native filesystem operation.
func TestTaskReadScratchCPUDarwinInventoryDecode(t *testing.T) {
	const (
		ino  = int(unsafe.Offsetof(unix.Dirent{}.Ino))
		rec  = int(unsafe.Offsetof(unix.Dirent{}.Reclen))
		nam  = int(unsafe.Offsetof(unix.Dirent{}.Namlen))
		name = int(unsafe.Offsetof(unix.Dirent{}.Name))
	)
	entry := func(n string) []byte {
		b := make([]byte, (name+len(n)+1+7)&^7)
		binary.NativeEndian.PutUint64(b[ino:ino+8], 7)
		binary.NativeEndian.PutUint16(b[rec:rec+2], uint16(len(b)))
		binary.NativeEndian.PutUint16(b[nam:nam+2], uint16(len(n)))
		copy(b[name:], n)
		return b
	}
	for _, buf := range [][]byte{nil, entry("."), entry(".."), append(entry("."), entry("..")...)} {
		if e := decode(buf); e != nil {
			t.Fatal(e)
		}
	}
	if e := decode(entry("unexpected")); !errors.Is(e, NonEmpty) {
		t.Fatal(e)
	}
	for _, kind := range []string{"truncated", "zero-record", "zero-inode", "oversized-record", "name-overflow", "missing-nul"} {
		t.Run(kind, func(t *testing.T) {
			b := entry(".")
			switch kind {
			case "truncated":
				b = b[:name]
			case "zero-record":
				binary.NativeEndian.PutUint16(b[rec:rec+2], 0)
			case "zero-inode":
				binary.NativeEndian.PutUint64(b[ino:ino+8], 0)
			case "oversized-record":
				binary.NativeEndian.PutUint16(b[rec:rec+2], uint16(len(b)+1))
			case "name-overflow":
				binary.NativeEndian.PutUint16(b[nam:nam+2], 256)
			case "missing-nul":
				b[name+1] = 'x'
			}
			if e := decode(b); !errors.Is(e, Unavailable) {
				t.Fatal(e)
			}
		})
	}
}
