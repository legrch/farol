package turn

import (
	"slices"
	"strings"
	"time"
)

const callPrefix = "farol_call_"

// Mention is one input item of a request that names a tool call.
type Mention struct {
	ID string
	// Call: a function_call or function_call_output item.
	Call bool
}

// Request is what names a request of the host.
type Request struct {
	Thread string
	// Key is the digest of the host's turn identity; its first 16 characters
	// tag the turn's call IDs.
	Key string
	// Binding is the digest of what a continuation may not change.
	Binding  string
	Mentions []Mention
}

// Receipt answers a request: refused with Code, a continuation of Turn, or a
// new Turn holding its thread and a slot. Round names the new turn's first
// response.
type Receipt struct {
	Turn         ID
	Round        RoundID
	Continuation bool
	Code         Code
}

// Record is what the durable store answered for a new turn's identity and
// intent. The zero value is no answer and admits nothing.
type Record uint8

const (
	RecordUnavailable Record = iota + 1
	RecordAdmitted
	RecordReplayed
	RecordConflict
	RecordUnknown
)

// Step answers a step of an admission. Release says the durable record is to be
// removed, because it is proven that nothing was sent.
type Step struct {
	Code    Code
	Release bool
	Epoch   uint64
}

// Receive routes a request. A new one is held and takes its slot in the same
// step that checks the limit.
func (r Route) Receive(q Request) (Route, Receipt) {
	if !sha256(q.Key) || !sha256(q.Binding) || q.Thread == "" {
		return r, Receipt{Code: TurnState}
	}
	tag := q.Key[:16]
	continues := slices.ContainsFunc(q.Mentions, func(m Mention) bool { return m.Call && issuedAs(m.ID, tag) })
	// A reservation is not yet a turn of the host: a repeat that arrives while
	// the first is being admitted is answered by the record, as any repeat is.
	for id, e := range r.turns {
		if e.open && e.stage != reserved && e.key == q.Key {
			if !continues {
				return r, Receipt{Code: ContinuationRequired}
			}
			return r, Receipt{Turn: id, Continuation: true}
		}
	}
	for _, e := range r.turns {
		if !e.open {
			continue
		}
		for _, c := range e.calls {
			if slices.ContainsFunc(q.Mentions, func(m Mention) bool { return m.ID == c.id }) {
				return r, Receipt{Code: ContinuationForeign}
			}
		}
	}
	if continues {
		return r, Receipt{Code: ContinuationMissing}
	}
	if r.drained {
		return r, Receipt{Code: ProviderClosed}
	}
	if r.Active() >= Limit {
		return r, Receipt{Code: ProviderBusy}
	}
	next := r.clone()
	next.last++
	round := RoundID(next.number())
	next.turns[next.last] = entry{thread: q.Thread, key: q.Key, binding: q.Binding, stage: reserved, open: true, round: round}
	return next, Receipt{Turn: next.last, Round: round}
}

// Abandon drops a held request that was refused before its record was asked for.
func (r Route) Abandon(id ID) (Route, Code) {
	if r.turns[id].stage != reserved {
		return r, TurnState
	}
	next := r.clone()
	delete(next.turns, id)
	return next, ""
}

// Admit takes the store's answer. The turn's lifetime runs from an admission.
func (r Route) Admit(id ID, answer Record, now time.Time) (Route, Step) {
	e := r.turns[id]
	if e.stage != reserved {
		return r, Step{Code: TurnState}
	}
	next := r.clone()
	code := Code("")
	switch answer {
	case RecordAdmitted:
		if !r.drained && e.open {
			e.stage, e.deadline = admitted, now.Add(Lifetime)
			next.turns[id] = e
			return next, Step{}
		}
		delete(next.turns, id)
		return next, Step{Code: ProviderClosed, Release: true}
	case RecordReplayed:
		code = AlreadySubmitted
	case RecordConflict:
		code = IntentConflict
	case RecordUnavailable:
		code = JournalUnavailable
	default:
		code = StateUnknown
	}
	delete(next.turns, id)
	return next, Step{Code: code}
}

// issuedAs says whether a call ID has the shape of one issued to the tag.
func issuedAs(id, tag string) bool {
	digits, ok := strings.CutPrefix(id, callPrefix)
	return ok && len(digits) == 32 && strings.HasPrefix(digits, tag) && hexadecimal(digits)
}

func hexadecimal(value string) bool {
	return strings.Trim(value, "0123456789abcdef") == ""
}
