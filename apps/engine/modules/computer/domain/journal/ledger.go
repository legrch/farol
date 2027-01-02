package journal

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

type StopLedger struct {
	Entries []StopEntry `json:"entries"`
	// Released names an unfinished entry of an earlier lifetime that a proven
	// fresh start released. It is never stored: the entry stays as it is.
	Released string `json:"-"`
}

func (l StopLedger) Valid() bool {
	if l.Entries == nil || len(l.Entries) > MaxStopEntries {
		return false
	}
	seen := map[string]bool{}
	pending := 0
	for _, e := range l.Entries {
		if !e.Valid() {
			return false
		}
		for _, id := range []string{e.Request.OperationID, e.Request.StopEffectID, e.Request.SettingsEffectID, e.Request.CleanupEffectID, e.Request.ChildOperationID} {
			if id == "" {
				continue
			}
			if seen[id] {
				return false
			}
			seen[id] = true
		}
		if !e.Terminal() {
			pending++
		}
	}
	return pending <= 1
}

// Pending reports whether an original Stop restricts.
func (l StopLedger) Pending() bool {
	for _, e := range l.Entries {
		if !e.Terminal() && (l.Released == "" || e.Request.OperationID != l.Released) {
			return true
		}
	}
	return false
}

// Unfinished reports an original Stop that nobody finished, released or not:
// only the owner's own start may connect over what it left.
func (l StopLedger) Unfinished() bool {
	return slices.ContainsFunc(l.Entries, func(e StopEntry) bool { return !e.Terminal() })
}

// WithoutReleased is the ledger without the released entry, false where it
// holds none. A released entry certifies nothing and no transition names it.
func (l StopLedger) WithoutReleased() (StopLedger, bool) {
	out := l.Clone()
	out.Entries = slices.DeleteFunc(out.Entries, func(e StopEntry) bool {
		return !e.Terminal() && e.Request.OperationID == l.Released
	})
	out.Released = ""
	return out, len(out.Entries) != len(l.Entries)
}

func (l StopLedger) Find(id string) (StopEntry, bool) {
	for _, e := range l.Entries {
		if e.Request.OperationID == id {
			return e.Clone(), true
		}
	}
	return StopEntry{}, false
}

func (l StopLedger) Clone() StopLedger {
	out := StopLedger{
		Entries:  make([]StopEntry, len(l.Entries)),
		Released: l.Released,
	}
	for i, e := range l.Entries {
		out.Entries[i] = e.Clone()
	}
	return out
}

func (l StopLedger) Begin(r StopRequest) (StopLedger, bool, error) {
	if !l.Valid() || !ValidStopRequest(r) {
		return StopLedger{}, false, domain.ErrStopRefused
	}
	if old, ok := l.Find(r.OperationID); ok {
		if old.Request != r {
			return StopLedger{}, false, domain.ErrStopRefused
		}
		return l.Clone(), false, nil
	}
	if l.Pending() {
		return StopLedger{}, false, domain.ErrStopPending
	}
	// At most one entry is unfinished on disk: a released one goes in the same
	// write that admits its successor.
	next, _ := l.WithoutReleased()
	if len(next.Entries) >= MaxStopEntries {
		return StopLedger{}, false, domain.ErrStopCapacity
	}
	next.Entries = append(next.Entries, StopEntry{
		Request: r,
		Phase:   StopAdmissionIntent,
	})
	if !next.Valid() {
		return StopLedger{}, false, domain.ErrStopRefused
	}
	return next, true, nil
}

// Retire drops the oldest entry that kept does not name, to make room for a
// successor. Nothing goes while the newest restricts; before that one, every
// entry is finished or was released. false says none can go.
func (l StopLedger) Retire(kept func(operationID string) bool) (StopLedger, bool) {
	if l.Pending() {
		return l, false
	}
	for i, e := range l.Entries {
		if !kept(e.Request.OperationID) {
			out := l.Clone()
			out.Entries = slices.Delete(out.Entries, i, i+1)
			return out, true
		}
	}
	return l, false
}

// Update accepts only a single original next phase. Repeating an intent or ACK
// is observation-only and cannot produce a fresh effect permit.
func (l StopLedger) Update(id string, next StopEntry) (StopLedger, error) {
	if !l.Valid() || !next.Valid() || next.Request.OperationID != id {
		return StopLedger{}, domain.ErrStopRefused
	}
	out := l.Clone()
	for i, old := range out.Entries {
		if old.Request.OperationID != id {
			continue
		}
		if old.Request != next.Request || old.Terminal() || old.Phase == StopUnresolved {
			return StopLedger{}, domain.ErrStopRefused
		}
		if next.Phase == StopRefusedBeforeDispatch {
			if old.Phase != StopAdmissionIntent {
				return StopLedger{}, domain.ErrStopRefused
			}
		} else if next.Phase == StopUnresolved {
			if next.UnresolvedAt != old.Phase {
				return StopLedger{}, domain.ErrStopRefused
			}
		} else if stopRank(next.Phase) != stopRank(old.Phase)+1 {
			return StopLedger{}, domain.ErrStopRefused
		}
		if old.Closure != nil && (next.Closure == nil || *old.Closure != *next.Closure) {
			return StopLedger{}, domain.ErrStopRefused
		}
		if old.SettingsIntent != nil && (next.SettingsIntent == nil || *old.SettingsIntent != *next.SettingsIntent) {
			return StopLedger{}, domain.ErrStopRefused
		}
		if old.SettingsAck != nil && (next.SettingsAck == nil || *old.SettingsAck != *next.SettingsAck) {
			return StopLedger{}, domain.ErrStopRefused
		}
		if old.CleanupAck != nil && (next.CleanupAck == nil || *old.CleanupAck != *next.CleanupAck) {
			return StopLedger{}, domain.ErrStopRefused
		}
		out.Entries[i] = next.Clone()
		if !out.Valid() {
			return StopLedger{}, domain.ErrStopRefused
		}
		return out, nil
	}
	return StopLedger{}, domain.ErrStopRefused
}
