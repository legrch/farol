package scratch

import (
	"context"

	"github.com/legrch/farol/pkg/profile"
)

func (s *owner) checkPins(ctx context.Context, child bool) error {
	if ctx == nil || ctx.Err() != nil {
		return fail(Unavailable)
	}
	for i, d := range s.dirs {
		if ctx.Err() != nil {
			return fail(Unavailable)
		}
		current, err := s.os.Stat(d.FD)
		if err != nil {
			return classify(err)
		}
		if current != d.Meta {
			return fail(Changed)
		}
		physical, err := s.os.PhysicalPath(d.FD)
		if err != nil {
			return classify(err)
		}
		if physical != d.Path {
			return fail(Changed)
		}
		var named profile.Metadata
		if d.Parent < 0 {
			named, err = s.os.StatRoot()
		} else {
			p := s.dirs[d.Parent]
			named, err = s.os.StatEntry(p.FD, d.Name)
			if err == nil {
				up, e := s.os.StatEntry(d.FD, "..")
				if e != nil {
					return classify(e)
				}
				if !profile.Same(up, p.Meta) {
					return fail(Changed)
				}
			}
		}
		if err != nil {
			return classify(err)
		}
		if named != d.Meta {
			return fail(Changed)
		}
		if child && i == len(s.dirs)-1 && !profile.DirectoryValid(current, s.uid, true) {
			return fail(Refused)
		}
	}
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	return nil
}

func (s *owner) observe(ctx context.Context) error {
	if err := s.checkPins(ctx, true); err != nil {
		return err
	}
	if err := s.os.Empty(s.dirs[len(s.dirs)-1].FD); err != nil {
		return classify(err)
	}
	return s.checkPins(ctx, true)
}
