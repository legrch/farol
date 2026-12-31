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

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// patience is how long a raise waits for another one.
const patience = 30 * time.Second

// A call that only reads gives way to the summary phase, so it can be asked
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
// Capability's turn guards them.
type readers struct {
	under  map[*reader]struct{}
	takers map[*taker]struct{}
}

type Capability struct {
	files    repo.Fence
	now      func() time.Time
	patience time.Duration

	// turn guards owned and readers: one value in it is the right to read or
	// change them.
	turn    chan struct{}
	owned   map[string]bool
	readers readers
	yield   time.Duration
}

var (
	_ capability.ShellHistory   = (*Capability)(nil)
	_ capability.ExecutionFence = (*Capability)(nil)
)

func New(files repo.Fence, now func() time.Time) *Capability {
	return &Capability{files: files, now: now, patience: patience, turn: make(chan struct{}, 1), owned: map[string]bool{},
		readers: readers{under: map[*reader]struct{}{}, takers: map[*taker]struct{}{}}, yield: yield}
}

func (s *Capability) owns(name string) bool {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	return s.owned[name]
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

// exclusive takes the fence alone, ending the calls that only read, which are
// told why.
func (s *Capability) exclusive(ctx context.Context, why error) (repo.FenceLock, error) {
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

func (s *Capability) raise(ctx context.Context, operation domain.Operation) (err error) {
	mutation, err := s.files.Mutation(ctx, s.patience)
	if err != nil {
		return domain.Refused(err)
	}
	defer func() { err = released(err, mutation) }()
	ctx = context.WithoutCancel(ctx)
	record := domain.Record{Operation: operation, RaisedAt: s.now().UTC().Format("2006-01-02T15:04:05.000Z")}
	if !record.Valid() {
		return domain.ErrRecord
	}
	lock, err := s.exclusive(ctx, domain.ErrActive)
	if err != nil {
		return err
	}
	defer func() { err = released(err, lock) }()
	names, _, err := s.files.Entries()
	if err != nil {
		return domain.Refused(err)
	}
	for _, name := range names {
		if domain.Marked(name) {
			return domain.ErrShell
		}
	}
	return domain.Refused(s.files.Write(record))
}

// remove unlinks entries and makes the removals durable.
func (s *Capability) remove(names []string) error {
	removed := false
	for _, name := range names {
		gone, err := s.files.Remove(name)
		removed = removed || gone
		if err != nil {
			return changed(err, removed)
		}
	}
	if removed {
		return domain.Doubtful(s.files.Sync())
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
