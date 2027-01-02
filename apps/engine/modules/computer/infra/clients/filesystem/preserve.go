//go:build darwin || linux

package filesystem

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// What a replacement keeps of the file it takes the place of, besides its
// bytes and its mode. mutation.md holds the decision per kind.
const (
	keptAttributes     = 64
	keptAttributeBytes = 1 << 20
)

// attributeKind says what a replacement does with one extended attribute.
type attributeKind int

const (
	// attributeDescribes is left out only where the new file cannot hold it.
	attributeDescribes attributeKind = iota
	// attributeGuards restricts or grants access: without it there is no edit.
	attributeGuards
	// attributeSystem is written by the system for itself and is not copied.
	attributeSystem
)

type extendedAttribute struct {
	name   string
	value  []byte
	guards bool
}

// keptMetadata is read from the file to be replaced before anything is staged.
type keptMetadata struct {
	uid  uint32
	gid  uint32
	mode uint32
	// attributes holds the descriptive ones first: an access list can take
	// away the right to write the others.
	attributes []extendedAttribute
	platform   platformMetadata
}

func (nativeMutation) inspect(fd int) (keptMetadata, error) {
	var s unix.Stat_t
	if err := unix.Fstat(fd, &s); err != nil {
		return keptMetadata{}, notKept()
	}
	kept := keptMetadata{
		uid:  s.Uid,
		gid:  s.Gid,
		mode: uint32(s.Mode),
	}
	attributes, err := readAttributes(fd, keptAttributes, keptAttributeBytes)
	if err != nil {
		return keptMetadata{}, err
	}
	kept.attributes = attributes
	if kept.platform, err = inspectPlatform(fd, &s); err != nil {
		return keptMetadata{}, err
	}
	return kept, nil
}

// keep gives the new file, which the account can still write, the owner, the
// group and the attributes of the old one. The caller sets the mode next.
func (nativeMutation) keep(fd int, kept keptMetadata) error {
	var s unix.Stat_t
	if err := unix.Fstat(fd, &s); err != nil {
		return notKept()
	}
	if s.Gid != kept.gid {
		// A group that the mode treats like everyone else decides nothing.
		if err := unix.Fchown(fd, -1, int(kept.gid)); err != nil && groupDecides(kept) {
			return notKept()
		}
	}
	// Only a privileged account may give a file away.
	if s.Uid != kept.uid {
		_ = unix.Fchown(fd, int(kept.uid), -1)
	}
	for _, attribute := range kept.attributes {
		if held, err := readAttribute(fd, attribute.name, keptAttributeBytes); err == nil && bytes.Equal(held, attribute.value) {
			continue
		}
		if err := unix.Fsetxattr(fd, attribute.name, attribute.value, 0); err != nil && (attribute.guards || !cannotHold(err)) {
			return notKept()
		}
	}
	if err := keepPlatform(fd, kept); err != nil {
		return err
	}
	return nil
}

func (nativeMutation) seal(fd int, kept keptMetadata) error {
	return sealPlatform(fd, kept)
}

func groupDecides(kept keptMetadata) bool {
	return kept.mode&unix.S_ISGID != 0 || kept.mode>>3&7 != kept.mode&7 || groupNamed(kept)
}

// cannotHold is a volume or a kernel that takes no such attribute, or has no
// room for it.
func cannotHold(err error) bool {
	for _, known := range []error{unix.ENOTSUP, unix.EOPNOTSUPP, unix.EPERM, unix.EACCES, unix.ENOSPC, unix.EDQUOT, unix.E2BIG, unix.ERANGE, unix.ENAMETOOLONG} {
		if errors.Is(err, known) {
			return true
		}
	}
	return false
}

// attributeNames lists at most count names; a volume without attributes has
// none.
func attributeNames(fd, count int) ([]string, error) {
	// The longest name of either platform and its end byte.
	list := make([]byte, count*256)
	n, err := unix.Flistxattr(fd, list)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) {
		return nil, nil
	}
	if err != nil {
		return nil, notKept()
	}
	if n == 0 {
		return nil, nil
	}
	names := strings.Split(strings.TrimSuffix(string(list[:n]), "\x00"), "\x00")
	if len(names) > count {
		return nil, notKept()
	}
	return names, nil
}

// readAttributes reads what is to be copied, at most count names and room
// bytes of values.
func readAttributes(fd, count, room int) ([]extendedAttribute, error) {
	names, err := attributeNames(fd, count)
	if err != nil {
		return nil, err
	}
	var attributes []extendedAttribute
	for _, name := range names {
		kind := classifyAttribute(name)
		if kind == attributeSystem {
			continue
		}
		value, err := readAttribute(fd, name, room)
		if err != nil {
			return nil, notKept()
		}
		room -= len(value)
		attributes = append(attributes, extendedAttribute{
			name:   name,
			value:  value,
			guards: kind == attributeGuards,
		})
	}
	slices.SortStableFunc(attributes, func(a, b extendedAttribute) int {
		switch {
		case a.guards == b.guards:
			return 0
		case b.guards:
			return -1
		}
		return 1
	})
	return attributes, nil
}

var errAttributeSize = errors.New("attribute limit")

func readAttribute(fd int, name string, room int) ([]byte, error) {
	size, err := unix.Fgetxattr(fd, name, nil)
	if err != nil {
		return nil, err
	}
	if size > room {
		return nil, errAttributeSize
	}
	value := make([]byte, size)
	if size == 0 {
		return value, nil
	}
	n, err := unix.Fgetxattr(fd, name, value)
	if err != nil {
		return nil, err
	}
	return value[:n], nil
}
