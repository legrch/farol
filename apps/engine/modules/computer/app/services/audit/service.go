// Package audit is the one owner of the operations log in a running backend:
// it takes what the writers record, answers what is retained, and appends the
// end of the processes it observes. An entry whose write is not confirmed is
// reported unknown and never written again.
package audit

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// errUnavailable refuses every call of a launch that has no state directory:
// nothing was read or written.
var errUnavailable = failure.New(failure.Refused, "OPERATION_LOG_UNAVAILABLE")

// errExpired refuses a page of a snapshot that is no longer held.
var errExpired = failure.New(failure.Refused, "OPERATION_SNAPSHOT_EXPIRED")

// Clock is the time entries are kept and pruned by.
type Clock interface{ Now() time.Time }

// Gate orders the service's work on one log.
type Gate interface {
	Lock()
	Unlock()
}

// Dependencies are the service's ports. Repository is nil where this launch has
// no operations directory, and Ends nil where no process can be observed.
type Dependencies struct {
	Repository repo.Audit
	Ends       peer.ProcessEnds
	Clock      Clock
	Limits     audit.Limits
	Generation string
	Gate       Gate
	// Interrupted names each command that never settled by a key of its own, which
	// every launch gives it again, and tells when it began.
	Interrupted func() map[string]time.Time
}

// Service owns the log of one backend lifetime.
type Service struct {
	Dependencies

	// Guarded by Gate. labels is nil until the owner's workspaces are told.
	labels []audit.Label
	told   bool
	own    audit.Counters
	// unsaved says that own holds counts the disk has not taken. They stay owed
	// until a save succeeds.
	unsaved bool
	pruned  time.Time
	held    []held
	// reads counts the revisions this backend has named.
	reads    int
	unknown  map[audit.Process]bool
	observer *audit.Observer
	// stopping is the start of the core's own stop, stopped that its end was
	// written.
	stopping *audit.Entry
	stopped  bool
	// executions are the entries of the last trusted read that name one, which
	// is all the observer judges, and known while nothing was written since.
	// Every entry of this launch is written here, so the background turns of an
	// engine nobody uses read no file.
	executions []audit.Entry
	known      bool
}

// New composes the service; it touches nothing until it is called.
func New(d Dependencies) *Service {
	return &Service{Dependencies: d, unknown: map[audit.Process]bool{}, observer: audit.NewObserver(d.Generation)}
}

func (s *Service) open() error {
	if s == nil || s.Repository == nil {
		return errUnavailable
	}
	return nil
}

// ready is a context that may still start work.
func ready(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil {
		return errUnavailable
	}
	return nil
}
