// Package ledger is the one owner of the ledger of one-shot ChatGPT
// operations: what a preview or an attachment of the chat window
// has promised to send, sent and delivered.
//
// A change has three answers. A result is done: the record is stored and
// durable. A failure of kind failure.Refused wrote nothing. One of kind
// failure.Unknown may have written. Read, and a recovery with nothing to write,
// answer what is stored without syncing it.
//
// A done Intent does not by itself permit a Send: only the one that answers
// granted does.
package ledger

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// The failures this capability decides; a step the rules refuse fails with the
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

	// errDependencies refuses a capability without one of its ports.
	errDependencies = errors.New("the ledger capability needs all its ports")
)

// Deps are a Capability's ports; all are required.
type Deps struct {
	SaveObservation peerport.SaveObservation
	// Gate protects each journal change. A call to Computer runs outside it.
	Gate    owner.Gate
	Records repoport.Operations
	// Lease excludes other processes.
	Lease clientport.Lease
	Clock clientport.Clock
	Log   clientport.Log
}

// Capability owns the ledger of one profile. One Capability lives as long as the
// process: the journal is recovered once, before its first change.
type Capability struct {
	parts Deps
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
type restart struct {
	ran      bool
	writable bool
}

// New is inert: it calls no port.
func New(parts Deps) (*Capability, error) {
	if parts.SaveObservation == nil || parts.Gate == nil || parts.Records == nil || parts.Lease == nil || parts.Clock == nil || parts.Log == nil {
		return nil, errDependencies
	}
	return &Capability{
		parts:   parts,
		doubted: map[string]bool{},
	}, nil
}

var _ capabilityport.Ledger = (*Capability)(nil)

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
func (c *Capability) apply(ctx context.Context, id string, ch change) (answer operation.Record, wrote bool, err error) {
	var none operation.Record
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	switch {
	case ctx.Err() != nil:
		return none, false, ErrUnavailable
	case !operation.Identifier(id):
		return none, false, domain.ErrOperationValue
	case !c.shared.writable:
		return none, false, ErrUnavailable
	// In the same hold as the save that raised the doubt: nothing comes between.
	case ch.intent && c.doubted[id]:
		return none, false, errUnconfirmed
	}
	next, wrote, err := c.step(ctx, ch)
	// A record that was only read is not yet one that survives a crash.
	if err == nil && !wrote && c.parts.Records.Persist(context.WithoutCancel(ctx)) != nil {
		err = errUnconfirmed
	}
	if ch.intent && errors.Is(err, errUnconfirmed) {
		c.doubted[id] = true
	}
	if err != nil {
		return none, false, err
	}
	return next, wrote, nil
}

// step reads the record, asks the rule and saves. wrote false says that the
// record was left as it is. The gate is held.
func (c *Capability) step(ctx context.Context, ch change) (next operation.Record, wrote bool, err error) {
	var none operation.Record
	var hold clientport.Hold
	if ch.leased {
		held, err := c.exclude(ctx)
		if err != nil {
			return none, false, err
		}
		defer c.release(held)
		hold = held
	}
	stored, err := c.parts.Records.FindRecord(ctx)
	if err == nil && ch.preview && hold == nil && stored != nil && stored.Phase == operation.Prepared {
		taken, excluded := c.exclude(ctx)
		if excluded != nil {
			return none, false, excluded
		}
		defer c.release(taken)
		hold = taken
		stored, err = c.parts.Records.FindRecord(ctx)
	}
	if err != nil {
		return none, false, unread(err)
	}
	var held operation.Record
	if stored != nil {
		held = *stored
	}
	next, write, err := ch.rule(held, stored != nil, c.parts.Clock.Now())
	if err != nil {
		return none, false, err
	}
	if !write {
		return next, false, nil
	}
	if err := c.parts.Records.Save(ctx, repoport.OperationSaveParams{
		Next: next,
		Hold: hold,
	}); err != nil {
		if errors.Is(err, repoport.ErrOperationUnsaved) && !errors.Is(err, repoport.ErrOperationUnknown) {
			return none, false, unsaved(err)
		}
		return none, false, errUnconfirmed
	}
	return next, true, nil
}

// exclude takes the admission lease. A lease that cannot be used
// admits nothing.
func (c *Capability) exclude(ctx context.Context) (clientport.Hold, error) {
	acquireResult, err := c.parts.Lease.Acquire(ctx)
	if err != nil || acquireResult.Busy {
		return nil, errExcluded
	}
	held := acquireResult.Hold
	if held.Verify() != nil {
		c.release(held)
		return nil, errExcluded
	}
	return held, nil
}

// release gives the lease up. A failure here comes after the step was decided,
// so it cannot change the answer.
func (c *Capability) release(hold clientport.Hold) {
	if err := hold.Release(); err != nil {
		c.parts.Log.Println("ChatGPT operation lease release failed")
	}
}

// unread is why a record was not read; nothing was written.
func unread(err error) error {
	switch {
	case errors.Is(err, repoport.ErrOperationUnsafe):
		return errUnsafe
	case errors.Is(err, repoport.ErrOperationCorrupt):
		return errCorrupt
	}
	return ErrUnavailable
}

// unsaved is why a record was certainly not replaced.
func unsaved(err error) error {
	if errors.Is(err, clientport.ErrLeaseLost) {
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
func (c *Capability) observe(ctx context.Context, record operation.Record) error {
	record = durable(record)
	c.parts.Gate.Lock()
	if c.uncertain == record {
		err := c.unknownSave
		c.parts.Gate.Unlock()
		return err
	}
	if c.observing {
		c.parts.Gate.Unlock()
		return errUnconfirmed
	}
	c.observing = true
	partition := c.partition
	c.parts.Gate.Unlock()

	err := c.parts.SaveObservation(ctx, peerport.Observation{
		State:     string(record.Result.State),
		Code:      record.Result.Code,
		Updated:   record.Updated,
		Partition: partition,
	})

	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	c.observing = false
	if err == nil {
		return nil
	}
	switch failure.Of(err) {
	case failure.Refused, failure.Unavailable:
		return err
	}
	c.uncertain = record
	if own, classified := err.(*failure.Error); !classified || own.Kind() != failure.Unknown {
		err = failure.New(failure.Unknown, "SETTINGS_WRITE_FAILED")
	}
	c.unknownSave = err
	return err
}
