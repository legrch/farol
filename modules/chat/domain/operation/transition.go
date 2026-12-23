package operation

import "time"

// Every step takes what its journal holds, found false for nothing, and answers
// what the journal must hold. write false says that it already does.

// Prepare admits an operation: over nothing or an acknowledged one, or as the
// repeat of the preview that is there. An attempt is prepared once.
func Prepare(journal Journal, held Record, found bool, id string, kind Kind, at time.Time) (Record, bool, error) {
	switch {
	case !Identifier(id):
		return Record{}, false, ErrValue
	case !journal.Holds(id, kind):
		return Record{}, false, ErrConflict
	case journal.Deep() && found:
		return Record{}, false, ErrActive
	case found && held.Phase != Acknowledged:
		if held.Phase == Prepared && held.ID == id && held.Kind == kind {
			return held, false, nil
		}
		return Record{}, false, ErrActive
	}
	next := Record{ID: id, Kind: kind, Phase: Prepared, Created: at, Updated: at}
	if !next.Valid() {
		return Record{}, false, ErrValue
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
		held.Phase, held.Updated = Intended, at
		return held, true, nil
	}
	return Record{}, false, ErrTransition
}

// Retain keeps the result of a Send. A request that was only sent is a result of
// a deep test alone, and says nothing but that.
func Retain(journal Journal, held Record, found bool, id string, result Result, at time.Time) (Record, bool, error) {
	if err := require(held, found, id); err != nil {
		return Record{}, false, err
	}
	if result.State == SendRequested &&
		(!journal.Deep() || held.Kind != Readonly || result != Result{State: SendRequested}) {
		return Record{}, false, ErrTransition
	}
	if !result.Valid() {
		return Record{}, false, ErrValue
	}
	switch held.Phase {
	case Retained:
		if held.HasResult && held.Result == result {
			return held, false, nil
		}
		return Record{}, false, ErrConflict
	case Intended:
		return retained(held, result, at), true, nil
	}
	return Record{}, false, ErrTransition
}

// Refuse keeps the result of an operation that stopped before its intent: it is
// known that nothing was sent, so it keeps no facts of attachments.
func Refuse(held Record, found bool, id string, result Result, at time.Time) (Record, bool, error) {
	if err := require(held, found, id); err != nil {
		return Record{}, false, err
	}
	if held.Phase != Prepared || result.State != FailedBeforeSubmit && result.State != NotAuthenticated {
		return Record{}, false, ErrTransition
	}
	result.Attachments, result.Bytes, result.Cleanup = 0, 0, NoCleanup
	if !result.Valid() {
		return Record{}, false, ErrValue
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
		return Record{}, false, ErrTransition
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
	return Record{}, false, ErrTransition
}

func require(held Record, found bool, id string) error {
	switch {
	case !Identifier(id):
		return ErrValue
	case !found || held.ID != id:
		return ErrNotFound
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
