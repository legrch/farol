package ledger

import (
	"context"
	"errors"
	"testing"
	"time"

	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// attempt is one attempt kind a view reaches.
type attempt struct {
	id string
}

// carrier is a ledger record that may keep an attempt.
type carrier struct {
	*record
	a *attempt
}

var _ repoport.Ledger[*attempt] = (*view[*carrier, *attempt])(nil)

// viewHarness is one ledger of carriers over the harness's gates and claim
// set, and a view whose every port checks which gate it runs under.
type viewHarness struct {
	*harness
	ledger  *book[*carrier]
	view    *view[*carrier, *attempt]
	claimed []string
	// refuse, when set, refuses the next claim.
	refuse error
}

// Rest: this double stays in memory.
func (c *carrier) Rest() (*carrier, bool) { return nil, false }

func newViewHarness(t *testing.T) *viewHarness {
	t.Helper()
	h := &viewHarness{harness: newHarness(t)}
	var err error
	h.ledger, err = newBook[*carrier](Deps{
		Gate:   h.gate,
		Claims: h.claims,
		Ready:  h.probe.port(),
	})
	if err != nil {
		t.Fatal(err)
	}
	held := func(name string) {
		if !h.gate.held.Load() {
			t.Error(name, "ran without the ledger gate")
		}
	}
	h.view, err = newView(h.ledger, accessors[*carrier, *attempt]{
		Attempt: func(c *carrier) *attempt { held("Attempt"); return c.a },
		New: func(a *attempt) *carrier {
			held("New")
			return &carrier{
				record: &record{pending: true},
				a:      a,
			}
		},
		Failure: func(c *carrier) error { held("Failure"); return c.failure },
		Fail:    func(c *carrier, err error) { held("Fail"); c.failure = err },
		Settle:  func(c *carrier, settled bool) { held("Settle"); c.settled = settled },
		Claim: func(id string) error {
			if h.gate.held.Load() {
				t.Error("claim under the ledger gate")
			}
			if h.refuse != nil {
				return h.refuse
			}
			h.claimed = append(h.claimed, id)
			_, err := h.claims.Claim(context.Background(), claimcap.ClaimCommand{OperationID: id})
			return err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *viewHarness) admit(t *testing.T, id string, a *attempt, refusal ledger.Refusal) (ledger.Refusal, error) {
	t.Helper()
	return h.view.Admit(context.Background(), repoport.LedgerAdmission[*attempt]{
		OperationID: id,
		Attempt:     a,
		Decide: func(held repoport.LedgerHeld[*attempt]) ledger.Refusal {
			if !h.gate.held.Load() {
				t.Error("Decide ran without the ledger gate")
			}
			return refusal
		},
	})
}

func TestNewViewRefusesMissingPorts(t *testing.T) {
	h := newViewHarness(t)
	if _, err := newView[*carrier, *attempt](nil, accessors[*carrier, *attempt]{}); !errors.Is(err, errDependencies) {
		t.Fatal(err)
	}
	if _, err := newView(h.ledger, accessors[*carrier, *attempt]{Attempt: func(*carrier) *attempt { return nil }}); !errors.Is(err, errDependencies) {
		t.Fatal(err)
	}
}

// R2: Decide and every Access port but Claim run under the one ledger Gate;
// the claim runs after it is released, through the root's one claim set.
func TestViewAdmitInsertsUnderTheGateThenClaimsOutsideIt(t *testing.T) {
	h := newViewHarness(t)
	a := &attempt{id: "a"}
	refusal, err := h.admit(t, "op", a, ledger.Admitted)
	if refusal != ledger.Admitted || err != nil || len(h.claimed) != 1 || h.claimed[0] != "op" {
		t.Fatal(refusal, err, h.claimed)
	}
	var r *carrier
	under(h.ledger, func() { r = h.ledger.records["op"] })
	if r == nil || r.a != a || !r.pending {
		t.Fatal("record not inserted pending with its attempt", r)
	}
	if _, err := h.claims.Claim(context.Background(), claimcap.ClaimCommand{OperationID: "op"}); err == nil {
		t.Fatal("the claim did not reach the claim set")
	}
	if refusal, err := h.admit(t, "op", &attempt{}, ledger.Admitted); refusal != ledger.Exists || err != nil || len(h.claimed) != 1 {
		t.Fatal("an existing record was replaced or claimed again", refusal, err)
	}
}

func TestViewAdmitRefusalInsertsAndClaimsNothing(t *testing.T) {
	h := newViewHarness(t)
	for _, refusal := range []ledger.Refusal{ledger.Frozen, ledger.Draining, ledger.Reserved, ledger.Exhausted} {
		if got, err := h.admit(t, "op", &attempt{}, refusal); got != refusal || err != nil {
			t.Fatal(refusal, got, err)
		}
	}
	var records int
	under(h.ledger, func() { records = len(h.ledger.records) })
	if records != 0 || len(h.claimed) != 0 {
		t.Fatal("a refusal inserted or claimed")
	}
}

func TestViewAdmitPanicsOnAMalformedAdmissionAndLeavesTheLedger(t *testing.T) {
	h := newViewHarness(t)
	if got, err := h.admit(t, "op", &attempt{}, ledger.Admitted); got != ledger.Admitted || err != nil {
		t.Fatal(got, err)
	}
	var before *carrier
	under(h.ledger, func() { before = h.ledger.records["op"] })
	claims := len(h.claimed)
	admit := func(name string, cmd repoport.LedgerAdmission[*attempt]) {
		t.Helper()
		// The check precedes the Gate: a malformed admission never waits
		// behind it, so the armed Lock signal stays open.
		locked := h.gate.armAttempt()
		defer func() {
			if r := recover(); r != errNoRecord {
				t.Fatalf("%s: recovered %v, want ErrNoRecord", name, r)
			}
			select {
			case <-locked:
				t.Fatalf("%s: took the ledger gate before refusing", name)
			default:
			}
			h.gate.attempt.Store(nil)
		}()
		refusal, err := h.view.Admit(context.Background(), cmd)
		t.Fatalf("%s: returned %v %v instead of panicking", name, refusal, err)
	}
	admit("no attempt", repoport.LedgerAdmission[*attempt]{
		OperationID: "op",
		Decide: func(repoport.LedgerHeld[*attempt]) ledger.Refusal {
			return ledger.Admitted
		},
	})
	admit("no decide", repoport.LedgerAdmission[*attempt]{
		OperationID: "op",
		Attempt:     &attempt{},
	})
	var records int
	var kept *carrier
	under(h.ledger, func() { records, kept = len(h.ledger.records), h.ledger.records["op"] })
	if records != 1 || kept != before || len(h.claimed) != claims {
		t.Fatal("a malformed admission changed the ledger or claimed", records, len(h.claimed))
	}
	// The Gate is free: a panicking admission released nothing it held.
	h.view.With(func(repoport.LedgerHeld[*attempt]) {})
}

func TestViewAdmitReleasesTheGateWhenDecidePanics(t *testing.T) {
	h := newViewHarness(t)
	decidePanic := errors.New("decide panicked")
	func() {
		defer func() {
			if r := recover(); r != decidePanic {
				t.Fatalf("recovered %v, want the Decide sentinel", r)
			}
		}()
		_, _ = h.view.Admit(context.Background(), repoport.LedgerAdmission[*attempt]{
			OperationID: "op",
			Attempt:     &attempt{},
			Decide:      func(repoport.LedgerHeld[*attempt]) ledger.Refusal { panic(decidePanic) },
		})
	}()
	var records int
	under(h.ledger, func() { records = len(h.ledger.records) })
	if records != 0 || len(h.claimed) != 0 {
		t.Fatal("a panicking Decide inserted or claimed")
	}
	done := make(chan struct{})
	go func() { h.view.With(func(repoport.LedgerHeld[*attempt]) {}); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the Gate stayed held after Decide panicked")
	}
}

func TestViewAdmitReturnsAClaimRefusalWithThePendingRecord(t *testing.T) {
	h := newViewHarness(t)
	h.refuse = errUnavailable
	refusal, err := h.admit(t, "op", &attempt{}, ledger.Admitted)
	if refusal != ledger.Admitted || !errors.Is(err, errUnavailable) {
		t.Fatal(refusal, err)
	}
	var r *carrier
	under(h.ledger, func() { r = h.ledger.records["op"] })
	if r == nil || !r.pending {
		t.Fatal("a refused claim did not leave the record pending for its caller")
	}
}

func TestViewWithReadsAndChangesRecordsUnderTheGate(t *testing.T) {
	h := newViewHarness(t)
	a, b := &attempt{id: "a"}, &attempt{id: "b"}
	under(h.ledger, func() {
		h.ledger.records["a"] = &carrier{
			record: &record{pending: true},
			a:      a,
		}
		h.ledger.records["b"] = &carrier{
			record: &record{settled: true},
			a:      b,
		}
		h.ledger.records["plain"] = &carrier{record: &record{pending: true}}
		h.ledger.records["nil"] = nil
	})
	failure := errors.New("lost")
	calls := 0
	h.view.With(func(held repoport.LedgerHeld[*attempt]) {
		calls++
		if !h.gate.held.Load() {
			t.Error("With ran without the ledger gate")
		}
		if got, ok := held.Attempt("a"); got != a || !ok {
			t.Error("attempt a", got, ok)
		}
		if got, ok := held.Attempt("plain"); got != nil || !ok {
			t.Error("a record without this attempt kind", got, ok)
		}
		for _, id := range []string{"nil", "absent"} {
			if got, ok := held.Attempt(id); got != nil || ok || !held.Entry(id).Missing || held.Failure(id) != nil {
				t.Error("an absent record was found", id)
			}
			held.Finish(repoport.LedgerFinishParams{
				ID:      id,
				Outcome: ledger.Outcome{Settled: true},
			})
			held.Fail(repoport.FailParams{
				ID:  id,
				Err: failure,
			})
			held.Settle(repoport.SettleParams{
				ID:      id,
				Settled: true,
			})
		}
		if held.Entry("a").Phase != ledger.Pending || held.Len() != 4 {
			t.Error("entry or length")
		}
		held.Finish(repoport.LedgerFinishParams{
			ID:      "a",
			Outcome: ledger.Outcome{Failure: failure},
		})
		held.Settle(repoport.SettleParams{
			ID:      "b",
			Settled: false,
		})
		held.Fail(repoport.FailParams{
			ID:  "b",
			Err: failure,
		})
		if held.Entry("a").Phase != ledger.Unsettled || held.Failure("a") != failure || held.Entry("b").Phase != ledger.Unsettled || held.Failure("b") != failure {
			t.Error("finish, settle or fail")
		}
		held.State().Draining = true
		seen := map[string]*attempt{}
		for id, value := range held.Attempts() {
			seen[id] = value
		}
		if len(seen) != 2 || seen["a"] != a || seen["b"] != b {
			t.Error("attempts", seen)
		}
		entries := 0
		held.Entries()(func(ledger.Entry) bool { entries++; return true })
		if entries != 4 {
			t.Error("entries", entries)
		}
	})
	var draining bool
	under(h.ledger, func() { draining = h.ledger.state.Draining })
	if calls != 1 || !draining || h.gate.held.Load() {
		t.Fatal("With did not run once and release the gate")
	}
}

func TestViewHeldPanicsAfterItsCallback(t *testing.T) {
	h := newViewHarness(t)
	var kept repoport.LedgerHeld[*attempt]
	h.view.With(func(held repoport.LedgerHeld[*attempt]) { kept = held })
	defer func() {
		if recover() == nil {
			t.Fatal("a held ledger was used after its callback")
		}
	}()
	kept.Len()
}
