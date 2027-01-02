// Package fence is the owner of the Computer execution fence: the phase during
// which no Computer tool may run, and the shell commands whose end is not yet
// proven. One Capability is one owner. A shell marker fences every call: this
// owner reserves none.
//
// An admission covers one call, while it runs. A command that runs on after the
// call that started it has returned holds none, and the product reserves no
// marker for it, so a summary phase can be raised beside such a command.
package fence

import (
	"context"
	"errors"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// patience is how long a raise waits for another one.
const patience = 30 * time.Second

// yield is how long a taker waits for the calls it ended, and so the longest it
// keeps new ones waiting.
const yield = 2 * time.Second

// reader is one admission of a call that only reads. It gives way to the summary
// phase, so it can be asked again.
type reader struct {
	end  func(why error)
	gone chan struct{}
}

// taker is someone taking the fence alone. Its context ends when it has the
// fence, or failed to, and at its deadline at the latest.
type taker struct {
	taking context.Context
}

// readers are those admissions and whoever is taking the fence from them. The
// Capability's turn guards them.
type readers struct {
	under  map[*reader]struct{}
	takers map[*taker]struct{}
}

type Capability struct {
	files    repoport.Fence
	now      func() time.Time
	patience time.Duration

	// turn guards readers: one value in it is the right to read or change them.
	turn    chan struct{}
	readers readers
	yield   time.Duration
}

var (
	_ capabilityport.ShellHistory   = (*Capability)(nil)
	_ capabilityport.ExecutionFence = (*Capability)(nil)
)

func New(files repoport.Fence, now func() time.Time) *Capability {
	return &Capability{
		files:    files,
		now:      now,
		patience: patience,
		turn:     make(chan struct{}, 1),
		readers: readers{
			under:  map[*reader]struct{}{},
			takers: map[*taker]struct{}{},
		},
		yield: yield,
	}
}

// changed classifies a failure by whether anything had already changed.
func changed(err error, done bool) error {
	if done {
		return fence.Doubtful(err)
	}
	return fence.Refused(err)
}

// released reports a lock that could not be given up: the change under it may
// stand, so nothing about it is claimed.
func released(err error, lock repoport.FenceLock) error {
	if failed := lock.Release(); failed != nil {
		return fence.Doubtful(errors.Join(err, failed))
	}
	return err
}

// exclusive takes the fence alone, ending the calls that only read, which are
// told why.
func (s *Capability) exclusive(ctx context.Context, why error) (repoport.FenceLock, error) {
	defer s.clear(ctx, why)()
	admission, err := s.files.LockAdmission(ctx, true)
	if err != nil {
		return nil, fence.Refused(err)
	}
	if admission.Busy {
		return nil, domain.ErrFenceBusy
	}
	return admission.Lock, nil
}

// remove unlinks entries and makes the removals durable.
func (s *Capability) remove(names []string) error {
	removed := false
	for _, name := range names {
		gone, err := s.files.RemoveEntry(name)
		removed = removed || gone
		if err != nil {
			return changed(err, removed)
		}
	}
	if removed {
		return fence.Doubtful(s.files.SyncEntries())
	}
	return nil
}

// join registers a reader. While the fence is being taken it waits, and no
// longer than the taker's deadline: one that never finished shuts nobody out.
func (s *Capability) join(ctx context.Context, end func(error)) (*reader, error) {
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
			joined := &reader{
				end:  end,
				gone: make(chan struct{}),
			}
			s.readers.under[joined] = struct{}{}
			<-s.turn
			return joined, nil
		}
		<-s.turn
		select {
		case <-ahead.Done():
		case <-ctx.Done():
			return nil, fence.Refused(ctx.Err())
		}
	}
}

func (s *Capability) leave(gone *reader) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	if _, ok := s.readers.under[gone]; ok {
		delete(s.readers.under, gone)
		close(gone.gone)
	}
}

// clear ends the readers, telling them why, and waits for them to go. New ones
// wait until the returned function is called.
func (s *Capability) clear(ctx context.Context, why error) func() {
	bound := s.files.BoundWait(ctx, s.yield)
	mine := &taker{bound.Context}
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
		case <-bound.Context.Done():
		}
	}
	return func() {
		s.turn <- struct{}{}
		delete(s.readers.takers, mine)
		<-s.turn
		bound.Cancel()
	}
}
