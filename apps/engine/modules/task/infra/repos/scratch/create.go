package scratch

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/legrch/farol/pkg/profile"
)

func (s *owner) allocate(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || !profile.ValidPath(s.parentPath) {
		return fail(Invalid)
	}
	if s.os == nil {
		return fail(Unsupported)
	}
	s.uid = s.os.Uid()
	fd, err := s.os.OpenRoot()
	if err != nil {
		return err
	}
	if fd < 0 {
		return fail(Refused)
	}
	s.dirs = append(s.dirs, profile.Directory{
		FD:     fd,
		Parent: -1,
		Path:   "/",
	})
	if s.dirs[0].Meta, err = s.os.Stat(fd); err != nil {
		return err
	}
	if !directoryValid(s.dirs[0].Meta, s.uid, false) {
		return fail(Refused)
	}
	for _, name := range strings.Split(s.parentPath[1:], "/") {
		if ctx.Err() != nil {
			return fail(Unavailable)
		}
		if err := s.pin(name); err != nil {
			return err
		}
	}
	p := s.dirs[len(s.dirs)-1]
	s.retained.Parent = describe(p)
	if !directoryValid(p.Meta, s.uid, true) {
		return fail(Refused)
	}
	if err := s.checkPins(ctx, false); err != nil {
		return err
	}
	name, err := s.os.Name()
	if err != nil {
		return err
	}
	if !validName(name) {
		return fail(Invalid)
	}
	s.retained.Child.Path = filepath.Join(p.Path, name)
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	if err := s.os.Mkdir(p.FD, name); err != nil {
		return err
	}
	s.retained.Created = true
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	beforePin := len(s.dirs)
	err = s.pin(name)
	if len(s.dirs) > beforePin {
		s.retained.Child = describe(s.dirs[len(s.dirs)-1])
	}
	if err != nil {
		return err
	}
	d := s.dirs[len(s.dirs)-1]
	s.retained.Child = describe(d)
	if !profile.DirectoryValid(d.Meta, s.uid, true) || d.Meta.Device != p.Meta.Device || profile.Same(d.Meta, p.Meta) {
		return fail(Refused)
	}
	return nil
}

func validName(n string) bool {
	if len(n) != len("farol-codex-read-")+32 || !strings.HasPrefix(n, "farol-codex-read-") {
		return false
	}
	for _, c := range n[len("farol-codex-read-"):] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
