package ledger

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// accessors is how a view reaches the attempts of one kind A on the ledger's
// records P. Composition supplies it from the record's fields, without
// branching. Every func except Claim is called only with the ledger Gate
// held; Claim is called only after the Gate is released.
type accessors[P recorded[P], A comparable] struct {
	// Attempt is the record's attempt of kind A, the zero A for none.
	Attempt func(P) A
	// New is the pending record of a newly admitted attempt.
	New func(A) P
	// Failure is the error the record keeps.
	Failure func(P) error
	// Fail keeps a later error on the record without changing its phase.
	Fail func(P, error)
	// Settle sets only whether the record is settled.
	Settle func(P, bool)
	// Claim claims an operation ID in the root's one claim set, the root's
	// claim set.
	Claim capabilityport.Operations
}

// view is one ledger as the owner of attempt kind A reaches it: it
// implements repo.Ledger[A] over the same records, the same Gate and the
// same rules, and holds no state of its own.
type view[P recorded[P], A comparable] struct {
	l *book[P]
	a accessors[P, A]
}

// newView returns the view of l for attempt kind A.
func newView[P recorded[P], A comparable](l *book[P], a accessors[P, A]) (*view[P, A], error) {
	if l == nil || a.Attempt == nil || a.New == nil || a.Failure == nil || a.Fail == nil || a.Settle == nil || a.Claim == nil {
		return nil, errDependencies
	}
	return &view[P, A]{
		l: l,
		a: a,
	}, nil
}

// AdmitOperation decides, inserts and releases the Gate in one critical section,
// then claims. A record already present for the ID is never replaced: it
// refuses as ledger.Exists whatever Decide returned.
//
// An admission without an attempt or a Decide is a programming error: Admit
// panics before it takes the Gate, so it never reports ledger.Admitted for a
// record it did not insert, which a caller would then finish.
func (v *view[P, A]) AdmitOperation(_ context.Context, cmd repoport.LedgerAdmission[A]) (ledger.Refusal, error) {
	var none A
	if cmd.Attempt == none || cmd.Decide == nil {
		panic(errNoRecord)
	}
	refusal := v.decide(cmd)
	if refusal != ledger.Admitted {
		return refusal, nil
	}
	return ledger.Admitted, v.a.Claim.Consume(cmd.OperationID)
}

// decide runs Decide and inserts the admitted record in one critical section.
// The Gate is released even when Decide panics.
func (v *view[P, A]) decide(cmd repoport.LedgerAdmission[A]) ledger.Refusal {
	v.l.gate.Lock()
	h := &held[P, A]{v: v}
	defer func() {
		h.left = true
		v.l.gate.Unlock()
	}()
	v.l.room()
	refusal := cmd.Decide(h)
	if _, exists := h.record(cmd.OperationID); refusal == ledger.Admitted && exists {
		refusal = ledger.Exists
	}
	if refusal == ledger.Admitted {
		v.l.insert(cmd.OperationID, v.a.New(cmd.Attempt))
	}
	return refusal
}

// WithGate runs fn once with the Gate held.
func (v *view[P, A]) WithGate(fn func(repoport.LedgerHeld[A])) {
	v.l.gate.Lock()
	h := &held[P, A]{v: v}
	defer func() {
		h.left = true
		v.l.gate.Unlock()
	}()
	fn(h)
}

// held is one held Gate. It panics when used after its callback returned.
type held[P recorded[P], A comparable] struct {
	v    *view[P, A]
	left bool
}

func (h *held[P, A]) live() *view[P, A] {
	if h.left {
		panic("operation: ledger used after its callback returned")
	}
	return h.v
}

// record is the operation's record; a key without a record is absent.
func (h *held[P, A]) record(id string) (P, bool) {
	var missing P
	r := h.live().l.lookup(id)
	return r, r != missing
}

func (h *held[P, A]) Attempt(id string) *repoport.AttemptResult[A] {
	r, ok := h.record(id)
	if !ok {
		return nil
	}
	return &repoport.AttemptResult[A]{Value: h.v.a.Attempt(r)}
}

func (h *held[P, A]) Entry(id string) ledger.Entry {
	r, _ := h.record(id)
	return entry(r)
}

func (h *held[P, A]) Failure(id string) error {
	r, ok := h.record(id)
	if !ok {
		return nil
	}
	return h.v.a.Failure(r)
}

func (h *held[P, A]) Finish(p repoport.LedgerFinishParams) {
	if r, ok := h.record(p.ID); ok {
		r.Finish(p.Outcome)
	}
}

func (h *held[P, A]) Fail(p repoport.FailParams) {
	if r, ok := h.record(p.ID); ok {
		h.v.a.Fail(r, p.Err)
	}
}

func (h *held[P, A]) Settle(p repoport.SettleParams) {
	if r, ok := h.record(p.ID); ok {
		h.v.a.Settle(r, p.Settled)
	}
}

func (h *held[P, A]) State() *ledger.State {
	return &h.live().l.state
}

func (h *held[P, A]) Len() int {
	return len(h.live().l.records)
}

func (h *held[P, A]) Entries() ledger.Entries {
	l := h.live().l
	return func(yield func(ledger.Entry) bool) {
		h.live()
		l.entries(yield)
	}
}

func (h *held[P, A]) Attempts() func(yield func(string, A) bool) {
	v := h.live()
	return func(yield func(string, A) bool) {
		var none A
		h.live()
		var missing P
		for id, r := range v.l.records {
			if r == missing {
				continue
			}
			if a := v.a.Attempt(r); a != none && !yield(id, a) {
				return
			}
		}
	}
}
