package access

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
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
	marked, err := s.disk.StopWitness()
	if err != nil {
		return err
	}
	raw, err := s.disk.ReadStopLedger()
	if marked && errors.Is(err, os.ErrNotExist) {
		if s.disk.Finish(disk.StopJournal, document.StopLedgerMaxBytes, func(raw []byte) bool {
			// A first ledger has one admission and nothing after it.
			first, e := document.DecodeStopLedger(s.binding, raw)
			return e == nil && len(first.Entries) == 1 && first.Entries[0].Phase == journal.StopAdmissionIntent
		}) != nil {
			return fault.Unavailable()
		}
		raw, err = s.disk.ReadStopLedger()
	}
	if !marked && errors.Is(err, os.ErrNotExist) {
		s.stops = journal.StopLedger{Entries: []journal.StopEntry{}}
		return nil
	}
	if !marked || errors.Is(err, os.ErrNotExist) {
		return fault.Unavailable()
	}
	if err != nil {
		return err
	}
	parsed, err := document.DecodeStopLedger(s.binding, raw)
	if err != nil {
		return err
	}
	if err = s.disk.QualifyStopLedger(raw); err != nil {
		return err
	}
	marked, err = s.disk.StopWitness()
	if err != nil || !marked {
		return fault.Unavailable()
	}
	s.stops = parsed
	s.stopLedgerDigest = disk.Digest(raw)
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
	marked, err := s.disk.StopWitness()
	if err != nil {
		s.poisoned = true
		return err
	}
	raw, err := s.disk.ReadStopLedger()
	if !s.stopPresent {
		if marked || !errors.Is(err, os.ErrNotExist) {
			s.poisoned = true
			return fault.Unavailable()
		}
		return nil
	}
	if !marked || err != nil || disk.Digest(raw) != s.stopLedgerDigest {
		s.poisoned = true
		return fault.Refuse(err)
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
		Ledger:     s.stops.Clone(),
		Present:    s.stopPresent,
		Restricted: s.stops.Pending(),
		Delivery:   "not_recorded",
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
			raw, encoded := document.EncodeStopLedger(s.binding, next)
			if encoded == nil && document.StopCompletionCapacity(raw, next.Entries[len(next.Entries)-1]) {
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

// STOP custody is entirely separate from current native Computer authority.
// Any current authority read still uses Store.check and its existing policy.
// A legacy marker or a successful historical certificate does not grant access.
var _ = authority.Fail
