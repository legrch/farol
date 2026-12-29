// Package fence is the owner of the Computer execution fence: the phase during
// which no Computer tool may run, and the shell commands whose end is not yet
// proven. One Service is one owner: the shell markers it reserved admit its own
// work and nobody else's.
//
// An admission covers one call, while it runs. A command that runs on after the
// call that started it has returned holds none, and the product reserves no
// marker for it, so a summary phase can be raised beside such a command.
package fence

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func (s *Service) keep(name string, owned bool) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	if owned {
		s.owned[name] = true
	} else {
		delete(s.owned, name)
	}
}

// changed classifies a failure by whether anything had already changed.
func changed(err error, done bool) error {
	if done {
		return domain.Doubtful(err)
	}
	return domain.Refused(err)
}

// released reports a lock that could not be given up: the change under it may
// stand, so nothing about it is claimed.
func released(err error, lock repo.FenceLock) error {
	if failed := lock.Release(); failed != nil {
		return domain.Doubtful(errors.Join(err, failed))
	}
	return err
}

func (s *Service) drains(on bool) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	s.draining = on
}

// exclusive takes the fence alone, ending the calls that only read, which are
// told why.
func (s *Service) exclusive(ctx context.Context, why error) (repo.FenceLock, error) {
	defer s.clear(ctx, why)()
	lock, busy, err := s.files.Admission(ctx, true)
	if err != nil {
		return nil, domain.Refused(err)
	}
	if busy {
		return nil, domain.ErrBusy
	}
	return lock, nil
}
