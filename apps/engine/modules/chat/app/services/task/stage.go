package task

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// copyLimit is how long a preparation waits for its files: half of the eight
// seconds the desktop waits for the answer.
const copyLimit = 4 * time.Second

// reservation is the one copy under way, from before its first read until its
// files are taken or removed.
type reservation struct {
	id string
	// abandoned: nothing of it is to be held or recorded.
	abandoned bool
	// overdue: its preparation was answered and the read has not returned.
	overdue bool
}

// preparing reports a preparation that is still waiting for its files. The gate
// is held.
func (s *Service) preparing() bool { return s.pending != nil && !s.pending.overdue }

// landed is what a copy ends with.
type landed struct {
	files []task.File
	err   error
}

// copied reads the selected files with the gate let go, so that a slow disk
// delays no other command. It waits at most copyLimit, and not for a caller that
// left: a read that is still out then is not waited for, its files go when it
// returns and no other file is taken in until then. The gate is held on entry
// and on return.
func (s *Service) copied(ctx context.Context, id string, paths []string) ([]task.File, error) {
	reserved := &reservation{id: id}
	s.pending = reserved
	reading, stop := context.WithCancel(ctx)
	read, late := make(chan landed, 1), make(chan struct{})
	alarm := s.parts.Clock.After(copyLimit, func() { close(late) })
	defer alarm.Stop()
	go func() {
		files, err := s.parts.Files.Stage(reading, id, paths)
		read <- landed{files, err}
	}()
	s.parts.Gate.Unlock()
	var got landed
	var gaveUp error
	select {
	case got = <-read:
	case <-late:
		gaveUp = task.ErrStaging
	case <-ctx.Done():
		gaveUp = ErrUnavailable
	}
	s.parts.Gate.Lock()
	if gaveUp != nil {
		reserved.overdue = true
		stop()
		go s.discarded(context.WithoutCancel(ctx), id, read)
		return nil, gaveUp
	}
	stop()
	s.pending = nil
	s.failed(got.err)
	switch {
	case got.err != nil:
		return nil, got.err
	case reserved.abandoned:
		s.removed(ctx, id)
		return nil, task.ErrAttachmentAbsent
	case ctx.Err() != nil:
		s.removed(ctx, id)
		return nil, ErrUnavailable
	}
	return got.files, nil
}

// discarded waits for a read that nobody else does and removes what it brought.
func (s *Service) discarded(ctx context.Context, id string, read <-chan landed) {
	got := <-read
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.failed(got.err)
	if got.err == nil {
		s.removed(ctx, id)
	}
	s.pending = nil
}

// failed latches the copy that a failed staging could not take back. The gate is
// held.
func (s *Service) failed(err error) {
	if errors.Is(err, task.ErrLeftover) {
		s.stayed()
	}
}
