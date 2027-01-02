package scratch

import (
	"path/filepath"

	"github.com/legrch/farol/pkg/profile"
)

func describe(d profile.Directory) Root {
	return Root{
		Path:     d.Path,
		Device:   d.Meta.Device,
		Inode:    d.Meta.Inode,
		OwnerUID: d.Meta.UID,
		Mode:     d.Meta.Mode & 07777,
	}
}

func directoryValid(m profile.Metadata, uid uint32, parent bool) bool {
	if m.Device == 0 || m.Inode == 0 || m.Mode&0170000 != profile.DirectoryType || m.Mode&06000 != 0 {
		return false
	}
	if parent {
		return m.UID == uid && m.Mode&01000 == 0 && m.Mode&0022 == 0 && m.Mode&0700 == 0700
	}
	// Root-owned sticky shared ancestors can occur above app.getPath("temp").
	// They do not make the selected final parent shared or owner-unqualified.
	return (m.UID == 0 || m.UID == uid) && (m.Mode&0022 == 0 || m.UID == 0 && m.Mode&01000 != 0)
}

func (s *owner) pin(name string) error {
	parent := len(s.dirs) - 1
	p := s.dirs[parent]
	named, err := s.os.StatEntry(p.FD, name)
	if err != nil {
		return err
	}
	if !directoryValid(named, s.uid, false) {
		return fail(Refused)
	}
	fd, err := s.os.OpenDirectory(p.FD, name)
	if err != nil {
		return err
	}
	if fd < 0 {
		return fail(Refused)
	}
	index := len(s.dirs)
	s.dirs = append(s.dirs, profile.Directory{
		FD:     fd,
		Parent: parent,
		Name:   name,
		Path:   filepath.Join(p.Path, name),
	})
	opened, err := s.os.Stat(fd)
	s.dirs[index].Meta = opened
	if err != nil {
		return err
	}
	if opened != named {
		return fail(Changed)
	}
	return nil
}
