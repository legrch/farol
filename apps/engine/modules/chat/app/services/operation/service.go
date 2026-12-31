// Package operation is the one owner of the ledger of one-shot ChatGPT
// operations: what a preview or an attachment of the chat window
// has promised to send, sent and delivered.
//
// A change has three answers. A result is done: the record is stored and
// durable. A failure of kind failure.Refused wrote nothing. One of kind
// failure.Unknown may have written. Read, and a recovery with nothing to write,
// answer what is stored without syncing it.
//
// A done Intent does not by itself permit a Send: only the one whose
// IntentResult is Granted does.
package operation

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// The failures this service decides; a step the rules refuse fails with the
// domain's errors. The codes are the desktop app's own words.
var (
	// ErrUnavailable: nothing was written, and no more is known.
	ErrUnavailable = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_FAILED")
	// errUnsafe and errCorrupt: the stored ledger is refused as it is.
	errUnsafe  = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_UNSAFE")
	errCorrupt = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_CORRUPT")
	// errExcluded reports lost or unavailable admission.
	errExcluded = failure.New(failure.Refused, "CHATGPT_TASK_PROMOTION_PENDING")
	// errUnconfirmed: the record may be stored, or what is stored may not
	// survive a crash. It is never answered as done or as refused.
	errUnconfirmed = failure.New(failure.Unknown, "CHATGPT_TASK_JOURNAL_FAILED")

	// errDependencies refuses a service without one of its ports.
	errDependencies = errors.New("the operation service needs all its ports")
)

// Dependencies are a Service's ports; all are required.
type Dependencies struct {
	SaveObservation peer.SaveObservation
	// Gate protects each journal change. A call to Computer runs outside it.
	Gate    domainowner.Gate
	Records repo.Operations
	// Lease excludes other processes.
	Lease client.Lease
	Clock client.Clock
	Log   client.Log
}

// Service owns the ledger of one profile. One Service lives as long as the
// process: the journal is recovered once, before its first change.
type Service struct {
	parts Dependencies
	// The gate guards the fields below.
	shared      restart
	partition   string
	observing   bool
	uncertain   operation.Record
	unknownSave error
	// doubted has every intent that may or may not be stored. No Send is allowed
	// for one in this process, so none is ever removed.
	doubted map[string]bool
}

// restart is what recovery made of the journal. One that was not recovered takes
// no change.
type restart struct{ ran, writable bool }

// New is inert: it calls no port.
func New(parts Dependencies) (*Service, error) {
	if parts.SaveObservation == nil || parts.Gate == nil || parts.Records == nil || parts.Lease == nil || parts.Clock == nil || parts.Log == nil {
		return nil, errDependencies
	}
	return &Service{parts: parts, doubted: map[string]bool{}}, nil
}

// change is one step of the journal and what it needs to be made.
type change struct {
	// leased serializes admission from the read through the save.
	leased bool
	// preview takes the lease for a record that is read as a preview, and reads
	// it again under it: an intent takes the lease too, so that none comes
	// between that read and the save.
	preview bool
	// intent marks the step that a Send waits for, which a doubt holds back.
	intent bool
	rule   func(held operation.Record, found bool, at time.Time) (next operation.Record, write bool, err error)
}

// apply makes the change a command asks for. The answered record is durable;
// wrote says that this call is the one that stored it.
func (s *Service) apply(ctx context.Context, id string, c change) (answer operation.Record, wrote bool, err error) {
	var none operation.Record
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	switch {
	case ctx.Err() != nil:
		return none, false, ErrUnavailable
	case !operation.Identifier(id):
		return none, false, operation.ErrValue
	case !s.shared.writable:
		return none, false, ErrUnavailable
	// In the same hold as the save that raised the doubt: nothing comes between.
	case c.intent && s.doubted[id]:
		return none, false, errUnconfirmed
	}
	next, wrote, err := s.step(ctx, c)
	// A record that was only read is not yet one that survives a crash.
	if err == nil && !wrote && s.parts.Records.Persist(context.WithoutCancel(ctx)) != nil {
		err = errUnconfirmed
	}
	if c.intent && errors.Is(err, errUnconfirmed) {
		s.doubted[id] = true
	}
	if err != nil {
		return none, false, err
	}
	return next, wrote, nil
}

// step reads the record, asks the rule and saves. wrote false says that the
// record was left as it is. The gate is held.
func (s *Service) step(ctx context.Context, c change) (next operation.Record, wrote bool, err error) {
	var none operation.Record
	var hold client.Hold
	if c.leased {
		held, err := s.exclude(ctx)
		if err != nil {
			return none, false, err
		}
		defer s.release(held)
		hold = held
	}
	held, found, err := s.parts.Records.Load(ctx)
	if err == nil && c.preview && hold == nil && found && held.Phase == operation.Prepared {
		taken, excluded := s.exclude(ctx)
		if excluded != nil {
			return none, false, excluded
		}
		defer s.release(taken)
		hold = taken
		held, found, err = s.parts.Records.Load(ctx)
	}
	if err != nil {
		return none, false, unread(err)
	}
	next, write, err := c.rule(held, found, s.parts.Clock.Now())
	if err != nil {
		return none, false, err
	}
	if !write {
		return next, false, nil
	}
	if err := s.parts.Records.Save(ctx, next, hold); err != nil {
		if errors.Is(err, repo.ErrOperationUnsaved) && !errors.Is(err, repo.ErrOperationUnknown) {
			return none, false, unsaved(err)
		}
		return none, false, errUnconfirmed
	}
	return next, true, nil
}

// exclude takes the admission lease. A lease that cannot be used
// admits nothing.
func (s *Service) exclude(ctx context.Context) (client.Hold, error) {
	held, busy, err := s.parts.Lease.Acquire(ctx)
	if err != nil || busy {
		return nil, errExcluded
	}
	if held.Verify() != nil {
		s.release(held)
		return nil, errExcluded
	}
	return held, nil
}

// release gives the lease up. A failure here comes after the step was decided,
// so it cannot change the answer.
func (s *Service) release(hold client.Hold) {
	if err := hold.Release(); err != nil {
		s.parts.Log.Println("ChatGPT operation lease release failed")
	}
}

// unread is why a record was not read; nothing was written.
func unread(err error) error {
	switch {
	case errors.Is(err, repo.ErrOperationUnsafe):
		return errUnsafe
	case errors.Is(err, repo.ErrOperationCorrupt):
		return errCorrupt
	}
	return ErrUnavailable
}

// unsaved is why a record was certainly not replaced.
func unsaved(err error) error {
	if errors.Is(err, client.ErrLeaseLost) {
		return errExcluded
	}
	return ErrUnavailable
}

// durable matches the journal's UTC millisecond precision, including after
// recovery has just retained an intent using the process clock.
func durable(record operation.Record) operation.Record {
	record.Created = record.Created.UTC().Truncate(time.Millisecond)
	record.Updated = record.Updated.UTC().Truncate(time.Millisecond)
	return record
}

// The journal describes Setup. Never hold the journal gate or
// admission lease across Computer's writer turn. A lost answer blocks the
// same write until a new process can recover from the durable document.
func (s *Service) observe(ctx context.Context, record operation.Record) error {
	record = durable(record)
	s.parts.Gate.Lock()
	if s.uncertain == record {
		err := s.unknownSave
		s.parts.Gate.Unlock()
		return err
	}
	if s.observing {
		s.parts.Gate.Unlock()
		return errUnconfirmed
	}
	s.observing = true
	partition := s.partition
	s.parts.Gate.Unlock()

	err := s.parts.SaveObservation(ctx, peer.Observation{
		State: string(record.Result.State), Code: record.Result.Code,
		Updated: record.Updated, Partition: partition,
	})

	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.observing = false
	if err == nil {
		return nil
	}
	switch failure.Of(err) {
	case failure.Refused, failure.Unavailable:
		return err
	}
	s.uncertain = record
	if own, classified := err.(*failure.Error); !classified || own.Kind() != failure.Unknown {
		err = failure.New(failure.Unknown, "SETTINGS_WRITE_FAILED")
	}
	s.unknownSave = err
	return err
}
