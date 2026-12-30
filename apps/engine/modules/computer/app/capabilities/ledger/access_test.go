package ledger

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// attempt is one attempt kind a view reaches.
type attempt struct{ id string }

// carrier is a ledger record that may keep an attempt.
type carrier struct {
	*record
	a     *attempt
	owner *ledger.RunToken
}

var _ repo.Ledger[*attempt] = (*view[*carrier, *attempt])(nil)

// testRun is the self-test run admissions in these tests keep.
var testRun = new(ledger.RunToken)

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
	h.ledger, err = newBook[*carrier](Dependencies{Gate: h.gate, Claims: h.claims, Staging: h.staging.ports()})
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
		Owner:   func(c *carrier) *ledger.RunToken { held("Owner"); return c.owner },
		New: func(a *attempt, owner *ledger.RunToken) *carrier {
			held("New")
			return &carrier{record: &record{pending: true}, a: a, owner: owner}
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
			_, err := h.claims.Claim(context.Background(), claim.ClaimCommand{OperationID: id})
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
	return h.view.Admit(context.Background(), repo.LedgerAdmission[*attempt]{OperationID: id, Attempt: a, Owner: testRun,
		Decide: func(held repo.LedgerHeld[*attempt]) ledger.Refusal {
			if !h.gate.held.Load() {
				t.Error("Decide ran without the ledger gate")
			}
			return refusal
		}})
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
	r := LedgerFixtureOf(h.ledger).Records()["op"]
	if r == nil || r.a != a || r.owner != testRun || !r.pending {
		t.Fatal("record not inserted pending with its attempt and owner", r)
	}
	if claim.FixtureOf(h.claims).Len() != 1 {
		t.Fatal("the claim did not reach the claim set")
	}
	if refusal, err := h.admit(t, "op", &attempt{}, ledger.Admitted); refusal != ledger.Exists || err != nil || len(h.claimed) != 1 {
		t.Fatal("an existing record was replaced or claimed again", refusal, err)
	}
}

func TestViewAdmitRefusalInsertsAndClaimsNothing(t *testing.T) {
	h := newViewHarness(t)
	for _, refusal := range []ledger.Refusal{ledger.Frozen, ledger.Draining, ledger.Reserved, ledger.Staging, ledger.Exhausted} {
		if got, err := h.admit(t, "op", &attempt{}, refusal); got != refusal || err != nil {
			t.Fatal(refusal, got, err)
		}
	}
	if len(LedgerFixtureOf(h.ledger).Records()) != 0 || len(h.claimed) != 0 {
		t.Fatal("a refusal inserted or claimed")
	}
}

func TestViewAdmitPanicsOnAMalformedAdmissionAndLeavesTheLedger(t *testing.T) {
	h := newViewHarness(t)
	if got, err := h.admit(t, "op", &attempt{}, ledger.Admitted); got != ledger.Admitted || err != nil {
		t.Fatal(got, err)
	}
	before := LedgerFixtureOf(h.ledger).Records()["op"]
	claims := len(h.claimed)
	admit := func(name string, cmd repo.LedgerAdmission[*attempt]) {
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
	admit("no attempt", repo.LedgerAdmission[*attempt]{OperationID: "op", Decide: func(repo.LedgerHeld[*attempt]) ledger.Refusal {
		return ledger.Admitted
	}})
	admit("no decide", repo.LedgerAdmission[*attempt]{OperationID: "op", Attempt: &attempt{}})
	records := LedgerFixtureOf(h.ledger).Records()
	if len(records) != 1 || records["op"] != before || len(h.claimed) != claims {
		t.Fatal("a malformed admission changed the ledger or claimed", len(records), len(h.claimed))
	}
	// The Gate is free: a panicking admission released nothing it held.
	h.view.With(func(repo.LedgerHeld[*attempt]) {})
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
		_, _ = h.view.Admit(context.Background(), repo.LedgerAdmission[*attempt]{OperationID: "op", Attempt: &attempt{},
			Decide: func(repo.LedgerHeld[*attempt]) ledger.Refusal { panic(decidePanic) }})
	}()
	if len(LedgerFixtureOf(h.ledger).Records()) != 0 || len(h.claimed) != 0 {
		t.Fatal("a panicking Decide inserted or claimed")
	}
	done := make(chan struct{})
	go func() { h.view.With(func(repo.LedgerHeld[*attempt]) {}); close(done) }()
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
	if r := LedgerFixtureOf(h.ledger).Records()["op"]; r == nil || !r.pending {
		t.Fatal("a refused claim did not leave the record pending for its caller")
	}
}

func TestViewWithReadsAndChangesRecordsUnderTheGate(t *testing.T) {
	h := newViewHarness(t)
	a, b := &attempt{id: "a"}, &attempt{id: "b"}
	records := LedgerFixtureOf(h.ledger).Records()
	records["a"] = &carrier{record: &record{pending: true}, a: a, owner: testRun}
	records["b"] = &carrier{record: &record{settled: true, scratch: true}, a: b}
	records["plain"] = &carrier{record: &record{pending: true}}
	records["nil"] = nil
	failure := errors.New("lost")
	calls := 0
	h.view.With(func(held repo.LedgerHeld[*attempt]) {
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
			held.Finish(id, ledger.Outcome{Settled: true})
			held.Fail(id, failure)
			held.Settle(id, true)
		}
		if held.Entry("a").Phase != ledger.Pending || held.Len() != 4 || held.ScratchPending() {
			t.Error("entry, length or scratch")
		}
		held.Finish("a", ledger.Outcome{Failure: failure})
		held.Settle("b", false)
		held.Fail("b", failure)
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
		owners, missing := map[string]*ledger.RunToken{}, 0
		held.Records()(func(id string, e ledger.Entry, owner *ledger.RunToken) bool {
			owners[id] = owner
			if e.Missing {
				missing++
			}
			return true
		})
		if len(owners) != 4 || owners["a"] != testRun || owners["b"] != nil || owners["plain"] != nil || owners["nil"] != nil || missing != 1 {
			t.Error("records", owners, missing)
		}
	})
	if calls != 1 || !LedgerFixtureOf(h.ledger).State().Draining || h.gate.held.Load() {
		t.Fatal("With did not run once and release the gate")
	}
}

func TestViewHeldPanicsAfterItsCallback(t *testing.T) {
	h := newViewHarness(t)
	var kept repo.LedgerHeld[*attempt]
	h.view.With(func(held repo.LedgerHeld[*attempt]) { kept = held })
	defer func() {
		if recover() == nil {
			t.Fatal("a held ledger was used after its callback")
		}
	}()
	kept.Len()
}
