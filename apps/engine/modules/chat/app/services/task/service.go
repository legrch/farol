// Package task is the one owner of the prepared ChatGPT task: whether a preview
// may be made, how long it lives, whether it is still current, whether it may be
// sent and what is kept of it. The task is held in memory only. The desktop app
// shows the preview, picks the files and drives the page.
//
// At most one task is held. A failure of kind failure.Refused wrote and sent
// nothing; one of kind failure.Unknown may have written the intent.
package task

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

var (
	// ErrUnavailable: nothing was done, and no more is known.
	ErrUnavailable = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_FAILED")
	// ErrUnconfirmed: an intent may be stored, so no Send follows.
	ErrUnconfirmed = failure.New(failure.Unknown, "CHATGPT_TASK_JOURNAL_FAILED")
	// ErrDependencies refuses a service without one of its ports.
	ErrDependencies = errors.New("the task service needs all its ports")
)

// Dependencies are a Service's ports; all are required.
type Dependencies struct {
	// Gate is held for one whole command, its ledger step included, and let go
	// while files are copied: see Prepare.
	Gate   domainowner.Gate
	Ledger client.Ledger
	// Saved keeps the conversation a finished task leaves.
	Saved client.Saved
	Files repo.Staging
	Clock client.Clock
	Log   client.Log
}

// Service holds the prepared task of one running core.
type Service struct {
	parts Dependencies
	// The gate guards the fields below.
	held *task.Task
	// pending is the one copy under way.
	pending *reservation
	// broken: a copy could not be removed, so no further file is taken in.
	broken bool
}

// New is inert: it calls no port.
func New(parts Dependencies) (*Service, error) {
	if parts.Gate == nil || parts.Ledger == nil || parts.Saved == nil || parts.Files == nil || parts.Clock == nil || parts.Log == nil {
		return nil, ErrDependencies
	}
	return &Service{parts: parts}, nil
}

// lock takes the gate for a command that is still wanted.
func (s *Service) lock(ctx context.Context) (unlock func(), err error) {
	s.parts.Gate.Lock()
	if ctx.Err() != nil {
		s.parts.Gate.Unlock()
		return nil, ErrUnavailable
	}
	return s.parts.Gate.Unlock, nil
}

// removed deletes the copies of one operation and reports whether they are
// gone. A removal that fails ends the taking in of files. The gate is held.
func (s *Service) removed(ctx context.Context, id string) bool {
	// What was started to be deleted is deleted also for a caller that left.
	if err := s.parts.Files.Remove(context.WithoutCancel(ctx), id); err != nil {
		s.stayed()
		return false
	}
	return true
}

// stayed ends the taking in of files: a copy could not be removed. The gate is
// held.
func (s *Service) stayed() {
	s.broken = true
	// The log names no file and no operation.
	s.parts.Log.Println("ChatGPT attachment copies were not removed")
}
