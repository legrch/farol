package filesystem

import (
	"bytes"
	"encoding/binary"
	"errors"
	"unsafe"

	"golang.org/x/sys/unix"
)

// macOS has no cgo-free wrapper for a file's access control list. It is read
// and written here as the attribute ATTR_CMN_EXTENDED_SECURITY, whose value is
// the kernel's struct kauth_filesec: a magic number, two 16-byte identifiers,
// the number of entries, the flags of the list and 24 bytes for each entry.
const (
	filesecMagic  = 0x012cc16d
	filesecHeader = 44
	filesecEntry  = 24
	filesecNone   = 0xffffffff
	// The most a list can hold, KAUTH_ACL_MAX_ENTRIES.
	filesecEntries = 128

	aceKindMask = 0xf
	aceDeny     = 2
	aceDelete   = 1 << 4

	reportFullSize = 0x4 // FSOPT_REPORT_FULLSIZE
)

const (
	// A file with one of these cannot be replaced, or cannot be given the
	// flag again.
	flagsRefused = unix.UF_IMMUTABLE | unix.SF_IMMUTABLE | unix.UF_APPEND | unix.SF_APPEND |
		0x00000080 | // UF_DATAVAULT
		0x00080000 | // SF_RESTRICTED
		0x00100000 // SF_NOUNLINK
	// The flags that describe the file. Compression belongs to the old bytes.
	flagsKept = unix.UF_NODUMP | unix.UF_OPAQUE | unix.UF_HIDDEN | 0x00000040 // UF_TRACKED
)

type platformMetadata struct {
	flags   uint32
	created unix.Timespec
	// list is the file's kauth_filesec, nil for a file without a list.
	list []byte
}

func classifyAttribute(name string) attributeKind {
	switch name {
	// macOS writes these itself and refuses anyone else's copy.
	case "com.apple.provenance", "com.apple.macl", "com.apple.decmpfs":
		return attributeSystem
	case "com.apple.quarantine", "com.apple.rootless":
		return attributeGuards
	}
	return attributeDescribes
}

func inspectPlatform(fd int, s *unix.Stat_t) (platformMetadata, error) {
	if s.Flags&flagsRefused != 0 {
		return platformMetadata{}, notKept()
	}
	list, err := readAccessList(fd)
	if err != nil || deniesDelete(list) {
		return platformMetadata{}, notKept()
	}
	return platformMetadata{
		flags:   s.Flags,
		created: s.Btim,
		list:    list,
	}, nil
}

// An access list names users and groups by identifier, never the owning group.
func groupNamed(keptMetadata) bool {
	return false
}

// deniesDelete reports an entry that forbids removing the file: a replacement
// removes it.
func deniesDelete(list []byte) bool {
	for at := filesecHeader; at+filesecEntry <= len(list); at += filesecEntry {
		flags := binary.LittleEndian.Uint32(list[at+16:])
		rights := binary.LittleEndian.Uint32(list[at+20:])
		if flags&aceKindMask == aceDeny && rights&aceDelete != 0 {
			return true
		}
	}
	return false
}

func keepPlatform(fd int, kept keptMetadata) error {
	// The creation date only describes, so a volume may refuse it.
	_ = setAttribute(fd, unix.ATTR_CMN_CRTIME, unsafe.Slice((*byte)(unsafe.Pointer(&kept.platform.created)), unsafe.Sizeof(kept.platform.created)))
	return nil
}

// sealPlatform sets what could stand in the way of the other copies: the flags
// and the access list.
func sealPlatform(fd int, kept keptMetadata) error {
	if wanted := kept.platform.flags & flagsKept; wanted != 0 {
		var s unix.Stat_t
		if err := unix.Fstat(fd, &s); err != nil {
			return notKept()
		}
		if err := unix.Fchflags(fd, int(s.Flags|wanted)); err != nil && !cannotHold(err) {
			return notKept()
		}
	}
	// The new file has the list of the old one, or none.
	return setAccessList(fd, kept.platform.list)
}

// private takes off a stage directory the list its parent passed down: a file
// staged in it would inherit that list, and another account could read the new
// content, or the list could stand in the way of the copies.
func (nativeMutation) private(fd int) error {
	return setAccessList(fd, nil)
}

// setAccessList makes the list of fd the wanted one, nil for none.
func setAccessList(fd int, wanted []byte) error {
	held, err := readAccessList(fd)
	if err != nil {
		return notKept()
	}
	if sameList(held, wanted) {
		return nil
	}
	list := wanted
	if list == nil {
		list = make([]byte, filesecHeader)
		binary.LittleEndian.PutUint32(list, filesecMagic)
		binary.LittleEndian.PutUint32(list[36:], filesecNone)
	}
	// An attrreference_t, the offset and length of the value, then the value.
	value := make([]byte, 8, 8+len(list))
	binary.LittleEndian.PutUint32(value, 8)
	binary.LittleEndian.PutUint32(value[4:], uint32(len(list)))
	if err := setAttribute(fd, unix.ATTR_CMN_EXTENDED_SECURITY, append(value, list...)); err != nil {
		return notKept()
	}
	// The read back is the proof: a list that differs refuses the edit.
	if held, err = readAccessList(fd); err != nil || !sameList(held, wanted) {
		return notKept()
	}
	return nil
}

// sameList compares the entries and flags of two lists.
func sameList(a, b []byte) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return bytes.Equal(a[36:], b[36:])
}

var errAccessList = errors.New("access list")

func readAccessList(fd int) ([]byte, error) {
	request := unix.Attrlist{
		Bitmapcount: unix.ATTR_BIT_MAP_COUNT,
		Commonattr:  unix.ATTR_CMN_EXTENDED_SECURITY,
	}
	// The total length, the reference to the value and the value.
	buffer := make([]byte, 4+8+filesecHeader+filesecEntries*filesecEntry)
	_, _, errno := unix.Syscall6(unix.SYS_FGETATTRLIST, uintptr(fd), uintptr(unsafe.Pointer(&request)),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), reportFullSize, 0)
	if errno == unix.ENOTSUP {
		return nil, nil
	}
	if errno != 0 {
		return nil, errno
	}
	total := int(binary.LittleEndian.Uint32(buffer))
	offset := int(int32(binary.LittleEndian.Uint32(buffer[4:])))
	length := int(binary.LittleEndian.Uint32(buffer[8:]))
	if total > len(buffer) {
		return nil, errAccessList
	}
	if length == 0 {
		return nil, nil
	}
	start := 4 + offset
	if start < 12 || length < filesecHeader || start+length > total {
		return nil, errAccessList
	}
	list := buffer[start : start+length]
	if binary.LittleEndian.Uint32(list) != filesecMagic {
		return nil, errAccessList
	}
	count := binary.LittleEndian.Uint32(list[36:])
	if count == filesecNone || count == 0 {
		return nil, nil
	}
	if count > filesecEntries || length < filesecHeader+int(count)*filesecEntry {
		return nil, errAccessList
	}
	return append([]byte(nil), list[:filesecHeader+int(count)*filesecEntry]...), nil
}

func setAttribute(fd int, common uint32, value []byte) error {
	request := unix.Attrlist{
		Bitmapcount: unix.ATTR_BIT_MAP_COUNT,
		Commonattr:  common,
	}
	_, _, errno := unix.Syscall6(unix.SYS_FSETATTRLIST, uintptr(fd), uintptr(unsafe.Pointer(&request)),
		uintptr(unsafe.Pointer(&value[0])), uintptr(len(value)), 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
