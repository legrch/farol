package operation

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// Every step takes what the journal holds, found false for nothing, and answers
// what the journal must hold. write false says that it already does.

// Prepare admits a new operation over an empty or settled ledger. A repeated
// preview keeps its place. An answered operation cannot start again.
func Prepare(held Record, found bool, id string, kind Kind, at time.Time) (Record, bool, error) {
	switch {
	case !Identifier(id):
		return Record{}, false, domain.ErrOperationValue
	case found && held.Phase == Acknowledged && held.HasResult && held.ID == id:
		// Delivery never renews the send, even for an unknown result.
		return Record{}, false, domain.ErrOperationConflict
	case found && held.Phase != Acknowledged:
		if held.Phase == Prepared && held.ID == id && held.Kind == kind {
			return held, false, nil
		}
		return Record{}, false, domain.ErrOperationActive
	}
	next := Record{
		ID:      id,
		Kind:    kind,
		Phase:   Prepared,
		Created: at,
		Updated: at,
	}
	if !next.Valid() {
		return Record{}, false, domain.ErrOperationValue
	}
	return next, true, nil
}

// Intend records that a Send may follow. A record that already says so is left
// as it is.
func Intend(held Record, found bool, id string, at time.Time) (Record, bool, error) {
	if err := require(held, found, id); err != nil {
		return Record{}, false, err
	}
	switch held.Phase {
	case Intended:
		return held, false, nil
	case Prepared:
		if held.HasResult {
			return Record{}, false, domain.ErrOperationConflict
		}
		held.Phase, held.Updated = Intended, at
		return held, true, nil
	}
	return Record{}, false, domain.ErrOperationTransition
}

// Retain keeps the result of a Send.
func Retain(held Record, found bool, id string, result Result, at time.Time) (Record, bool, error) {
	if err := require(held, found, id); err != nil {
		return Record{}, false, err
	}
	if result.State == SendRequested {
		return Record{}, false, domain.ErrOperationTransition
	}
	if !result.Valid() {
		return Record{}, false, domain.ErrOperationValue
	}
	switch held.Phase {
	case Retained:
		if held.HasResult && held.Result == result {
			return held, false, nil
		}
		return Record{}, false, domain.ErrOperationConflict
	case Intended:
		if held.HasResult && held.Result != result {
			return Record{}, false, domain.ErrOperationConflict
		}
		return retained(held, result, at), true, nil
	}
	return Record{}, false, domain.ErrOperationTransition
}

// Refuse keeps the result of an operation that stopped before its intent: it is
// known that nothing was sent, so it keeps no facts of attachments.
func Refuse(held Record, found bool, id string, result Result, at time.Time) (Record, bool, error) {
	if err := require(held, found, id); err != nil {
		return Record{}, false, err
	}
	if held.Phase != Prepared || held.HasResult || result.State != FailedBeforeSubmit && result.State != NotAuthenticated {
		return Record{}, false, domain.ErrOperationTransition
	}
	result.Attachments, result.Bytes, result.Cleanup = 0, 0, NoCleanup
	if !result.Valid() {
		return Record{}, false, domain.ErrOperationValue
	}
	return retained(held, result, at), true, nil
}

// Acknowledge records that the result was delivered.
func Acknowledge(held Record, found bool, id string, at time.Time) (Record, bool, error) {
	if err := require(held, found, id); err != nil {
		return Record{}, false, err
	}
	switch {
	case held.Phase == Acknowledged:
		return held, false, nil
	case held.Phase != Retained || !held.HasResult:
		return Record{}, false, domain.ErrOperationTransition
	}
	return acknowledged(held, at), true, nil
}

// Discard gives a preview up. Nothing that may have been sent is discarded.
func Discard(held Record, found bool, id string, at time.Time) (Record, bool, error) {
	if err := require(held, found, id); err != nil {
		return Record{}, false, err
	}
	switch held.Phase {
	case Acknowledged:
		return held, false, nil
	case Prepared:
		return acknowledged(held, at), true, nil
	}
	return Record{}, false, domain.ErrOperationTransition
}

func require(held Record, found bool, id string) error {
	switch {
	case !Identifier(id):
		return domain.ErrOperationValue
	case !found || held.ID != id:
		return domain.ErrOperationNotFound
	}
	return nil
}

func retained(held Record, result Result, at time.Time) Record {
	held.Phase, held.Updated, held.Result, held.HasResult = Retained, at, result, true
	return held
}

func acknowledged(held Record, at time.Time) Record {
	held.Phase, held.Updated = Acknowledged, at
	return held
}
