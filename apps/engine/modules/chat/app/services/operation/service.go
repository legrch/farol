// Package operation is the one owner of the ledger of one-shot ChatGPT
// operations: what a preview, an attachment or a deep test of the chat window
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

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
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
// process: each journal is recovered once, before its first change.
type Service struct {
	parts Dependencies
	// The gate guards the fields below.
	shared, deep restart
	partition    string
	observing    bool
	uncertain    operation.Record
	unknownSave  error
	// doubted has every intent that may or may not be stored. No Send is allowed
	// for one in this process, so none is ever removed.
	doubted map[intended]bool
}

// intended is the intent of one operation in one journal.
type intended struct {
	journal operation.Journal
	id      string
}

// restart is what recovery made of the shared journal or of the deep tests. One
// that was not recovered takes no change.
type restart struct{ ran, writable bool }

// New is inert: it calls no port.
func New(parts Dependencies) (*Service, error) {
	if parts.SaveObservation == nil || parts.Gate == nil || parts.Records == nil || parts.Lease == nil || parts.Clock == nil || parts.Log == nil {
		return nil, ErrDependencies
	}
	return &Service{parts: parts, doubted: map[intended]bool{}}, nil
}

// change is one step of one journal and what it needs to be made.
type change struct {
	journal operation.Journal
	// leased serializes admission from the read through the save.
	leased bool
	// hold, if given, is that lease already taken for several steps.
	hold client.Hold
	// preview takes the lease for a record that is read as a preview, and reads
	// it again under it: an intent takes the lease too, so that none comes
	// between that read and the save.
	preview bool
	// intent marks the step that a Send waits for, which a doubt holds back.
	intent bool
	// admit, if given, is asked under the lease before the record is read.
	admit func(context.Context) error
	rule  func(held operation.Record, found bool, at time.Time) (next operation.Record, write bool, err error)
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
	case !c.journal.Valid() || !operation.Identifier(id):
		return none, false, operation.ErrValue
	case c.journal.Deep() && !s.deep.writable, !c.journal.Deep() && !s.shared.writable:
		return none, false, ErrUnavailable
	// In the same hold as the save that raised the doubt: nothing comes between.
	case c.intent && s.doubted[intended{c.journal, id}]:
		return none, false, ErrUnconfirmed
	}
	next, wrote, err := s.step(ctx, c)
	// A record that was only read is not yet one that survives a crash.
	if err == nil && !wrote && s.parts.Records.Persist(context.WithoutCancel(ctx), c.journal) != nil {
		err = ErrUnconfirmed
	}
	if c.intent && errors.Is(err, ErrUnconfirmed) {
		s.doubted[intended{c.journal, id}] = true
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
	hold := c.hold
	if c.leased && hold == nil {
		held, err := s.exclude(ctx)
		if err != nil {
			return none, false, err
		}
		defer s.release(held)
		hold = held
	}
	if c.admit != nil {
		if err := c.admit(ctx); err != nil {
			return none, false, err
		}
	}
	held, found, err := s.parts.Records.Load(ctx, c.journal)
	if err == nil && c.preview && hold == nil && found && held.Phase == operation.Prepared {
		taken, excluded := s.exclude(ctx)
		if excluded != nil {
			return none, false, excluded
		}
		defer s.release(taken)
		hold = taken
		held, found, err = s.parts.Records.Load(ctx, c.journal)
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
	if err := s.parts.Records.Save(ctx, c.journal, next, hold); err != nil {
		if errors.Is(err, repo.ErrOperationUnsaved) && !errors.Is(err, repo.ErrOperationUnknown) {
			return none, false, unsaved(err)
		}
		return none, false, ErrUnconfirmed
	}
	return next, true, nil
}

// exclude takes the admission lease. A lease that cannot be used
// admits nothing.
func (s *Service) exclude(ctx context.Context) (client.Hold, error) {
	held, busy, err := s.parts.Lease.Acquire(ctx)
	if err != nil || busy {
		return nil, ErrExcluded
	}
	if held.Verify() != nil {
		s.release(held)
		return nil, ErrExcluded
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
