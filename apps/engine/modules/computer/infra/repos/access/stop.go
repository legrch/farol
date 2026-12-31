package access

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// StopState exposes protected historical custody only, never a Stop dispatch
// permit, native closure confirmation, Settings ACK or current approval.
type StopState struct {
	Ledger     journal.StopLedger
	Present    bool
	Restricted bool
	Delivery   string
}

// restoreStopLedger runs under the existing acquired access lifetime lock.
// A permanent first-presence witness with absent bytes, or bytes without their
// witness, is ALWAYS an error; no predecessor marker supplies a replacement. The
// one exception is no replacement: a first write killed between its witness and
// its name left its own whole bytes, which are named then.
func (s *Repo) restoreStopLedger() error {
	marked, err := s.disk.stopWitness()
	if err != nil {
		return err
	}
	raw, err := s.disk.readStopLedger()
	if marked && errors.Is(err, os.ErrNotExist) {
		if s.disk.finish(stopJournal, stopLedgerMaxBytes, func(raw []byte) bool {
			// A first ledger has one admission and nothing after it.
			first, e := decodeStopLedger(s.binding, raw)
			return e == nil && len(first.Entries) == 1 && first.Entries[0].Phase == journal.StopAdmissionIntent
		}) != nil {
			return unavailable()
		}
		raw, err = s.disk.readStopLedger()
	}
	if !marked && errors.Is(err, os.ErrNotExist) {
		s.stops = journal.StopLedger{Entries: []journal.StopEntry{}}
		return nil
	}
	if !marked || errors.Is(err, os.ErrNotExist) {
		return unavailable()
	}
	if err != nil {
		return err
	}
	parsed, err := decodeStopLedger(s.binding, raw)
	if err != nil {
		return err
	}
	if err = s.disk.qualifyStopLedger(raw); err != nil {
		return err
	}
	marked, err = s.disk.stopWitness()
	if err != nil || !marked {
		return unavailable()
	}
	s.stops = parsed
	s.stopLedgerDigest = digest(raw)
	s.stopPresent = true
	if parsed.Pending() {
		// Its writer held this store, which is held here: that lifetime is over.
		s.inheritedStopID = parsed.Entries[len(parsed.Entries)-1].Request.OperationID
	}
	return nil
}

// checkStopStorage is called from the SAME protected read/admission boundary
// as the access snapshot and C4 WAL. No earlier visible bytes can justify a
// fresh admission after a changed, corrupt, missing or foreign first witness.
func (s *Repo) checkStopStorage() error {
	marked, err := s.disk.stopWitness()
	if err != nil {
		s.poisoned = true
		return err
	}
	raw, err := s.disk.readStopLedger()
	if !s.stopPresent {
		if marked || !errors.Is(err, os.ErrNotExist) {
			s.poisoned = true
			return unavailable()
		}
		return nil
	}
	if !marked || err != nil || digest(raw) != s.stopLedgerDigest {
		s.poisoned = true
		return refuse(err)
	}
	return nil
}

func (s *Repo) StopStatus(ctx context.Context) (StopState, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return StopState{}, err
	}
	return StopState{
		Ledger: s.stops.Clone(), Present: s.stopPresent,
		Restricted: s.stops.Pending(), Delivery: "not_recorded",
	}, nil
}

// StopRestricted reports whether a durable original Stop is pending, which
// refuses an ordinary connector Close. A failed status read is returned as is.
func (s *Repo) StopRestricted(ctx context.Context) (bool, error) {
	state, err := s.StopStatus(ctx)
	return state.Restricted, err
}

// admission is the ledger with request, which it does not hold yet, admitted,
// and its bytes. A full one gives up its oldest history until the whole Stop
// fits: never custody that still binds or certifies.
func (s *Repo) admission(request journal.StopRequest) (journal.StopLedger, []byte, error) {
	history := s.stops
	for {
		next, _, err := history.Begin(request)
		if err == nil {
			raw, encoded := encodeStopLedger(s.binding, next)
			if encoded == nil && stopCompletionCapacity(raw, next.Entries[len(next.Entries)-1]) {
				return next, raw, nil
			}
			err = domain.ErrStopCapacity
		}
		if !errors.Is(err, domain.ErrStopCapacity) {
			return journal.StopLedger{}, nil, err
		}
		var retired bool
		if history, retired = history.Retire(s.certifies); !retired {
			return journal.StopLedger{}, nil, domain.ErrStopCapacity
		}
	}
}

// certifies reports whether a recorded transition names this Stop as its parent.
func (s *Repo) certifies(operationID string) bool {
	return slices.ContainsFunc(s.journal.Entries, func(e journal.Entry) bool {
		return e.Parent != nil && e.Parent.ParentOperationID == operationID
	})
}

// BeginStop admits only the original parent. The FIRST durable witness and
// admission record both finish readback before returning first=true. Existing
// identity is strictly observational; competing requests cannot dispatch.
func (s *Repo) BeginStop(ctx context.Context, request journal.StopRequest) (journal.StopEntry, bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return journal.StopEntry{}, false, err
	}
	if request.ProfileID != s.binding.ProfileID || request.OwnerID != s.binding.OwnerID ||
		request.ComputerID != s.binding.ComputerID || !journal.ValidStopRequest(request) {
		return journal.StopEntry{}, false, domain.ErrStopRefused
	}
	if previous, ok := s.stops.Find(request.OperationID); ok {
		if previous.Request != request {
			return journal.StopEntry{}, false, domain.ErrStopRefused
		}
		return previous, false, nil
	}
	// Even though the prerequisite is independently owned, a current or
	// unresolved C4 transition may not acquire another Stop parent.
	if s.transitionRestricted() {
		return journal.StopEntry{}, false, domain.ErrStopPending
	}
	next, raw, err := s.admission(request)
	if err != nil {
		return journal.StopEntry{}, false, err
	}
	if !s.stopPresent {
		err = s.disk.beginStopLedger(raw)
	} else {
		err = s.disk.updateStopLedger(raw, s.stopLedgerDigest)
	}
	if err != nil {
		s.poisoned = true
		return journal.StopEntry{}, false, err
	}
	s.stops, s.stopLedgerDigest, s.stopPresent = next, digest(raw), true
	if ctx.Err() != nil {
		// A late confirmed publication after cancellation is not permission
		// to start Stop; retain the original fenced record on disk.
		s.poisoned = true
		return journal.StopEntry{}, false, domain.ErrStopUnknown
	}
	// Only this confirmed first admission in this store lifetime holds the
	// ephemeral right to advance the original. Neither restore nor duplicate
	// BeginStop, a matching visible digest, or a terminal certificate grants it.
	s.activeStopID = request.OperationID
	s.stopWithdrawn = false
	entry, _ := next.Find(request.OperationID)
	return entry, true, nil
}

// STOP custody is entirely separate from current native Computer authority.
// Any current authority read still uses Store.check and its existing policy.
// A legacy marker or a successful historical certificate does not grant access.
var _ = authority.Fail
