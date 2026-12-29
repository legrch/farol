package connector

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
)

import "github.com/legrch/farol/apps/engine/kernel/domain/digest"

type Phase string

const (
	Claimed           Phase = "claimed"
	Prepared          Phase = "prepared"
	DispatchIntent    Phase = "dispatch_intent"
	SendAcknowledged  Phase = "send_acknowledged"
	Verified          Phase = "verified"
	RefusedBeforeSend Phase = "refused_before_send"
	OutcomeUnknown    Phase = "outcome_unknown"
)

type Receipt struct {
	CheckID string `json:"checkId"`
	Kind    string `json:"kind"`
	Digest  string `json:"digest"`
}

// Entry is the durable source of truth. A terminal response is separate from
// historical delivery to the original UI. Unknown effects remain restricted.
type Entry struct {
	Request Request      `json:"request"`
	Phase   Phase        `json:"phase"`
	Scope   *check.Scope `json:"scope,omitempty"`
	Receipt *Receipt     `json:"receipt,omitempty"`
}

// Journal is the complete operation history. It is never trimmed: an attempt,
// above all an unknown one, is never forgotten, so a replayed operation ID is
// always recognised and never runs again. Its size is not a reason to refuse.
type Journal struct {
	Entries []Entry `json:"entries"`
}

func (p Phase) Terminal() bool {
	return p == Verified || p == RefusedBeforeSend
}

// Settled phases can no longer advance. An unknown outcome is not terminal
// (it never becomes verified), but it no longer blocks a new owner check.
func (p Phase) Settled() bool {
	return p.Terminal() || p == OutcomeUnknown
}

func (e Entry) Valid() bool {
	if !ValidRequest(e.Request) {
		return false
	}
	if e.Scope != nil && !check.ValidScope(*e.Scope) {
		return false
	}
	if e.Receipt != nil {
		if !digest.Valid(e.Receipt.Digest) || (e.Receipt.Kind != "bootstrap" && e.Receipt.Kind != "status") ||
			(e.Scope == nil || e.Scope.CheckID != e.Receipt.CheckID) {
			return false
		}
	}
	switch e.Phase {
	case Claimed:
		return e.Scope == nil && e.Receipt == nil
	case Prepared, DispatchIntent, SendAcknowledged, OutcomeUnknown:
		return e.Scope != nil && e.Receipt == nil
	case RefusedBeforeSend:
		return e.Receipt == nil
	case Verified:
		return e.Scope != nil && e.Receipt != nil && string(e.Scope.Mode) == e.Receipt.Kind
	}
	return false
}

func (j Journal) Valid() bool {
	if j.Entries == nil {
		return false
	}
	seen := make(map[string]bool)
	unsettled := 0
	for _, e := range j.Entries {
		if !e.Valid() || seen[e.Request.OperationID] {
			return false
		}
		seen[e.Request.OperationID] = true
		if !e.Phase.Settled() {
			unsettled++
		}
	}
	return unsettled <= 1
}

func (j Journal) Clone() Journal {
	out := Journal{Entries: make([]Entry, len(j.Entries))}
	for i, e := range j.Entries {
		out.Entries[i] = e
		if e.Scope != nil {
			s := *e.Scope
			out.Entries[i].Scope = &s
		}
		if e.Receipt != nil {
			r := *e.Receipt
			out.Entries[i].Receipt = &r
		}
	}
	return out
}

func (j Journal) Find(id string) (Entry, bool) {
	for _, e := range j.Entries {
		if e.Request.OperationID == id {
			x := Entry{Request: e.Request, Phase: e.Phase}
			if e.Scope != nil {
				s := *e.Scope
				x.Scope = &s
			}
			if e.Receipt != nil {
				r := *e.Receipt
				x.Receipt = &r
			}
			return x, true
		}
	}
	return Entry{}, false
}

func (j Journal) Pending() bool {
	for _, e := range j.Entries {
		if !e.Phase.Settled() {
			return true
		}
	}
	return false
}

func (j Journal) Begin(req Request) (Journal, bool, error) {
	if !j.Valid() || !ValidRequest(req) {
		return Journal{}, false, ErrRefused
	}
	if old, ok := j.Find(req.OperationID); ok {
		if old.Request != req {
			return Journal{}, false, ErrRefused
		}
		return j.Clone(), false, nil
	}
	// Owner-clicked checks are unlimited. A new click supersedes an earlier
	// attempt that never settled (lost reply, quit mid-test): it is retained as
	// refused-before-send when nothing was prepared, otherwise as unknown. The
	// earlier record is never rewritten to verified and never re-sent.
	out := j.Clone()
	for i, e := range out.Entries {
		out.Entries[i] = settle(e)
	}
	out.Entries = append(out.Entries, Entry{Request: req, Phase: Claimed})
	if !out.Valid() {
		return Journal{}, false, ErrRefused
	}
	return out, true, nil
}

// settle closes an attempt whose process lifetime ended without settling it:
// nothing was prepared means it was never sent; anything later is unknown.
func settle(e Entry) Entry {
	if e.Phase.Settled() {
		return e
	}
	if e.Phase == Claimed {
		e.Phase = RefusedBeforeSend
	} else {
		e.Phase = OutcomeUnknown
	}
	return e
}

// Import absorbs a predecessor journal into this one. The predecessor image
// (0.5.24) reads and writes only its own journal, which this build leaves
// untouched; after a rollback and a roll-forward that journal can hold
// attempts this one has never seen. Each one is appended and settled, because
// the lifetime that could advance it has ended. An attempt both journals know
// must be the same attempt, at most less advanced in the predecessor's copy;
// anything else refuses, it is never merged or guessed.
func (j Journal) Import(legacy Journal) (Journal, error) {
	if !j.Valid() || !legacy.Valid() {
		return Journal{}, ErrRefused
	}
	out := j.Clone()
	for _, e := range legacy.Clone().Entries {
		known, ok := out.Find(e.Request.OperationID)
		if !ok {
			out.Entries = append(out.Entries, settle(e))
			continue
		}
		if known.Request != e.Request ||
			(e.Scope != nil && (known.Scope == nil || *known.Scope != *e.Scope)) ||
			(e.Receipt != nil && (known.Receipt == nil || *known.Receipt != *e.Receipt)) ||
			(e.Phase.Settled() && known.Phase != e.Phase) {
			return Journal{}, ErrRefused
		}
	}
	if !out.Valid() {
		return Journal{}, ErrRefused
	}
	return out, nil
}

func (j Journal) Advance(id string, next Entry) (Journal, error) {
	if !j.Valid() || !next.Valid() || next.Request.OperationID != id {
		return Journal{}, ErrRefused
	}
	out := j.Clone()
	for i, old := range out.Entries {
		if old.Request.OperationID != id {
			continue
		}
		if old.Request != next.Request || old.Phase.Terminal() || old.Phase == OutcomeUnknown ||
			(old.Scope != nil && (next.Scope == nil || *old.Scope != *next.Scope)) ||
			(old.Receipt != nil && (next.Receipt == nil || *old.Receipt != *next.Receipt)) {
			return Journal{}, ErrRefused
		}
		allowed := false
		switch old.Phase {
		case Claimed:
			allowed = next.Phase == Prepared || next.Phase == RefusedBeforeSend
		case Prepared:
			allowed = next.Phase == DispatchIntent || next.Phase == RefusedBeforeSend
		case DispatchIntent:
			// A matching Go-socket receipt is stronger than a lost browser Send
			// acknowledgement. It may close the original WITHOUT redispatch.
			allowed = next.Phase == SendAcknowledged ||
				next.Phase == Verified || next.Phase == OutcomeUnknown
		case SendAcknowledged:
			allowed = next.Phase == Verified || next.Phase == OutcomeUnknown
		}
		if !allowed {
			return Journal{}, ErrRefused
		}
		if next.Phase == Verified && next.Receipt == nil {
			return Journal{}, ErrRefused
		}
		out.Entries[i] = next
		if !out.Valid() {
			return Journal{}, ErrRefused
		}
		return out, nil
	}
	return Journal{}, ErrRefused
}
