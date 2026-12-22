package scratch

import (
	"encoding/binary"
	"errors"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// CPU-only decoder checks. All buffers are synthetic.
func TestTaskReadScratchCPULinuxInventoryDecode(t *testing.T) {
	const (
		ino  = int(unsafe.Offsetof(unix.Dirent{}.Ino))
		rec  = int(unsafe.Offsetof(unix.Dirent{}.Reclen))
		name = int(unsafe.Offsetof(unix.Dirent{}.Name))
	)
	entry := func(n string) []byte {
		b := make([]byte, (name+len(n)+1+7)&^7)
		binary.NativeEndian.PutUint64(b[ino:ino+8], 7)
		binary.NativeEndian.PutUint16(b[rec:rec+2], uint16(len(b)))
		copy(b[name:], n)
		return b
	}
	for _, buf := range [][]byte{nil, entry("."), entry(".."), append(entry("."), entry("..")...)} {
		if e := decode(buf); e != nil {
			t.Fatal(e)
		}
	}
	for _, buf := range [][]byte{entry("unexpected"), append(entry("."), entry("x")...), entry("...")} {
		if e := decode(buf); !errors.Is(e, NonEmpty) {
			t.Fatal(e)
		}
	}
	for _, kind := range []string{"truncated", "zero-record", "zero-inode", "oversized-record", "empty-name", "long-name", "missing-nul"} {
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
			case "empty-name":
				b[name] = 0
			case "long-name":
				b = append(entry(""), make([]byte, 264)...)
				binary.NativeEndian.PutUint16(b[rec:rec+2], uint16(len(b)))
				for i := name; i < name+256; i++ {
					b[i] = 'x'
				}
			case "missing-nul":
				for i := name; i < len(b); i++ {
					b[i] = '.'
				}
			}
			if e := decode(b); !errors.Is(e, Unavailable) {
				t.Fatal(e)
			}
		})
	}
}
