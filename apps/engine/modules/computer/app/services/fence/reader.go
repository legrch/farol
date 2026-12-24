package fence

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// A call that only reads gives way to whoever takes the fence alone, such as an
// update's drain or a summary phase: nobody is held off by what can be asked
// again.

// yield is how long a taker waits for the calls it ended, and so the longest it
// keeps new ones waiting.
const yield = 2 * time.Second

// reader is one admission of a call that only reads.
type reader struct {
	end  func(why error)
	gone chan struct{}
}

// taker is someone taking the fence alone. Its context ends when it has the
// fence, or failed to, and at its deadline at the latest.
type taker struct{ taking context.Context }

// readers are those admissions and whoever is taking the fence from them. The
// Service's turn guards them.
type readers struct {
	under  map[*reader]struct{}
	takers map[*taker]struct{}
}

// read is the lock of one reader's admission.
type read struct {
	repo.FenceLock
	leave func()
}

func (l read) Release() error {
	err := l.FenceLock.Release()
	l.leave()
	return err
}

// join registers a reader. While the fence is being taken it waits, and no
// longer than the taker's deadline: one that never finished shuts nobody out.
func (s *Service) join(ctx context.Context, end func(error)) (*reader, error) {
	for {
		s.turn <- struct{}{}
		var ahead context.Context
		for each := range s.readers.takers {
			if each.taking.Err() == nil {
				ahead = each.taking
				break
			}
		}
		if ahead == nil {
			joined := &reader{end: end, gone: make(chan struct{})}
			s.readers.under[joined] = struct{}{}
			<-s.turn
			return joined, nil
		}
		<-s.turn
		select {
		case <-ahead.Done():
		case <-ctx.Done():
			return nil, domain.Refused(ctx.Err())
		}
	}
}

func (s *Service) leave(gone *reader) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	if _, ok := s.readers.under[gone]; ok {
		delete(s.readers.under, gone)
		close(gone.gone)
	}
}

// clear ends the readers, telling them why, and waits for them to go. New ones
// wait until the returned function is called.
func (s *Service) clear(ctx context.Context, why error) func() {
	taking, done := s.files.Within(ctx, s.yield)
	mine := &taker{taking}
	s.turn <- struct{}{}
	s.readers.takers[mine] = struct{}{}
	var under []*reader
	for each := range s.readers.under {
		under = append(under, each)
	}
	<-s.turn
	for _, each := range under {
		each.end(why)
	}
	for _, each := range under {
		select {
		case <-each.gone:
		case <-taking.Done():
		}
	}
	return func() {
		s.turn <- struct{}{}
		delete(s.readers.takers, mine)
		<-s.turn
		done()
	}
}
