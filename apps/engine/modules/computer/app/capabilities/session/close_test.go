package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	grantcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/grant"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/refusal"
)

// The exact Close order: stop admission check, operation claim, negative
// authority before any shutdown IO, renewal detach and join, endpoint close,
// participant release, then disposition and the acknowledgement.
func TestCloseRunsItsStepsInOrder(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	h.calls.take()
	out, err := h.close("close", nil)
	if err != nil || out.Recovery != "settled" {
		t.Fatal(out, err)
	}
	requireCalls(t, h.calls.take(), "stop restricted", "claim close", "guard close", "detach first", "renewal joined",
		"transport close", "owner release", "approval 1", "disposition first", "acknowledge settled")
	if h.service.current != nil || h.service.closedDigest != "digest-close" {
		t.Fatal("closed slot stayed current or lost its digest")
	}
	if r := h.service.retained; r == nil || r.Seal.ParticipantID != "participant-first" {
		t.Fatal("clean ordinary close did not retain its participant")
	}
}

func TestOriginalStopCloseValidatesItsParentAndConsumesTheParticipant(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	h.calls.take()
	if _, err := h.close("close", func(c *connector.CloseCommand) { c.OriginalStopParent = "parent" }); err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "validate stop parent build backend runtime 7", "claim close", "guard close", "detach first",
		"renewal joined", "transport close", "gate", "owner withdraw stop parent", "gate free", "approval 1", "disposition first", "acknowledge settled")
	if h.service.retained != nil || h.service.closedParentID != "parent" {
		t.Fatal("original stop retained its participant or lost its parent")
	}
}

// Missing stop capabilities refuse exactly as the failed store assertion did:
// before the claim and before any close step.
func TestCloseRefusesBeforeAnyEffect(t *testing.T) {
	for name, setup := range map[string]func(*harness, *connector.CloseCommand){
		"no original stop validator": func(h *harness, c *connector.CloseCommand) {
			h.service.originalStop = nil
			c.OriginalStopParent = "parent"
		},
		"original stop mismatch": func(h *harness, c *connector.CloseCommand) {
			h.stop.validateErr = errors.New("other connector")
			c.OriginalStopParent = "parent"
		},
		"no stop restriction":  func(h *harness, _ *connector.CloseCommand) { h.service.restriction = nil },
		"stop pending":         func(h *harness, _ *connector.CloseCommand) { h.stop.restricted = true },
		"crossed binding":      func(_ *harness, c *connector.CloseCommand) { c.Binding.RuntimeID = "other" },
		"claimed operation ID": func(h *harness, _ *connector.CloseCommand) { h.root.claimErr = errors.New("claimed") },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			slot := h.open("first")
			var cmd *connector.CloseCommand
			_, err := h.close("close", func(c *connector.CloseCommand) { setup(h, c); cmd = c })
			if err == nil {
				t.Fatal("close admitted")
			}
			if name == "claimed operation ID" {
				if !errors.Is(err, h.root.claimErr) {
					t.Fatal("claim refusal changed", err)
				}
			} else if !refusal.Is(err, workspace.Unavailable()) {
				t.Fatal("refusal changed", err)
			}
			for _, call := range h.calls.take() {
				if call == "guard close" || call == "transport close" || call == "owner withdraw" || call == "owner release" || (call == "claim close" && name != "claimed operation ID") {
					t.Fatal("refused close had an effect", call, cmd.OperationID)
				}
			}
			if h.service.current != slot || slot.Closing() {
				t.Fatal("refused close changed the slot")
			}
		})
	}
}

func TestCloseWithoutAcknowledgementRefusesBeforeClaim(t *testing.T) {
	h := newHarness(t)
	slot := h.open("first")
	h.calls.take()
	_, err := h.service.Close(context.Background(), capabilityport.StartSessionsCloseParams{
		Command: connector.CloseCommand{
			OperationID: "close",
			Binding:     h.binding,
			Ordinary:    true,
		},
		Acknowledge: nil,
	})
	if !refusal.Is(err, workspace.Unavailable()) || h.service.current != slot || slot.Closing() {
		t.Fatal("close without acknowledgement", err)
	}
	if calls := h.calls.take(); len(calls) != 0 {
		t.Fatal("unexpected close effects", calls)
	}
}

func TestCloseWithoutASlotRefuses(t *testing.T) {
	h := newHarness(t)
	if _, err := h.close("close", nil); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal(err)
	}
	if got := h.calls.take(); len(got) != 0 {
		t.Fatal(got)
	}
}

// The endpoint's files go once the close that was told nobody reads them has
// settled every handle; a failed close keeps them.
func TestACloseRetiresTheEndpointOnlyWhenItsClientIsGone(t *testing.T) {
	gone := func(cmd *connector.CloseCommand) { cmd.ClientGone = true }
	for name, test := range map[string]struct {
		change func(*connector.CloseCommand)
		fail   error
		want   int
	}{
		"gone":          {gone, nil, 1},
		"not proven":    {nil, nil, 0},
		"failed handle": {gone, errors.New("unsettled endpoint"), 0},
	} {
		h := newHarness(t)
		h.open("first")
		h.transport.closeErr = test.fail
		h.calls.take()
		_, err := h.close("close", test.change)
		if calls := h.calls.take(); !errors.Is(err, test.fail) || countOf(calls, "transport retire") != test.want {
			t.Fatal(name, err, calls)
		}
	}
}

// A failed close keeps the slot and its error; every later Close returns that
// memoized error after its own claim, with no second close IO.
func TestFailedCloseIsMemoizedWithoutSecondIO(t *testing.T) {
	h := newHarness(t)
	slot := h.open("first")
	h.transport.closeErr = errors.New("unsettled endpoint")
	h.calls.take()
	if _, err := h.close("close", nil); !errors.Is(err, h.transport.closeErr) {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "stop restricted", "claim close", "guard close", "detach first", "renewal joined",
		"transport close", "gate", "owner withdraw", "gate free")
	if h.service.current != slot || !slot.Closing() || h.service.retained != nil {
		t.Fatal("failed close dropped the slot or retained its participant")
	}
	h.transport.closeErr = nil
	if _, err := h.close("again", nil); err == nil || err.Error() != "unsettled endpoint" {
		t.Fatal("memoized error lost", err)
	}
	requireCalls(t, h.calls.take(), "stop restricted", "claim again")
	if err := h.service.Shutdown(context.Background()); err == nil {
		t.Fatal("shutdown settled a failed slot")
	}
	requireCalls(t, h.calls.take())
}

// A failed withdrawal of an original Stop is the answer of that Close: nothing
// is acknowledged, the slot stays, and no later Close or Shutdown withdraws again
// or turns it into a success.
func TestAFailedOriginalStopIsNeverAcknowledged(t *testing.T) {
	h := newHarness(t)
	slot := h.open("first")
	lost := errors.New("store")
	h.owner.stopErr = lost
	h.calls.take()
	out, err := h.close("close", func(c *connector.CloseCommand) { c.OriginalStopParent = "parent" })
	if out != nil || !errors.Is(err, lost) {
		t.Fatal(out, err)
	}
	requireCalls(t, h.calls.take(), "validate stop parent build backend runtime 7", "claim close", "guard close", "detach first",
		"renewal joined", "transport close", "gate", "owner withdraw stop parent", "gate free")
	kept := func(step string) {
		t.Helper()
		if h.service.current != slot || !slot.Closing() || h.service.closed != nil || h.service.closedDigest != "" || h.service.retained != nil {
			t.Fatal(step, h.service.current, h.service.closed, h.service.closedDigest, h.service.retained)
		}
	}
	kept("close")
	h.owner.stopErr = nil
	if out, err := h.close("again", func(c *connector.CloseCommand) { c.OriginalStopParent = "parent" }); out != nil || err == nil {
		t.Fatal("the second Close settled", out, err)
	}
	if err := h.service.Shutdown(context.Background()); err == nil {
		t.Fatal("shutdown settled a failed original Stop")
	}
	for _, call := range h.calls.take() {
		if strings.HasPrefix(call, "owner ") || strings.HasPrefix(call, "acknowledge") || strings.HasPrefix(call, "withdraw retained") {
			t.Fatal("asked again", call)
		}
	}
	kept("later")
}

// A participant is retained only by a clean ordinary Close of a slot that knew
// it.
func TestOnlyACleanOrdinaryCloseRetainsTheParticipant(t *testing.T) {
	for name, test := range map[string]struct {
		setup  func(*harness, *connector.CloseCommand)
		want   string
		retain bool
	}{
		"ordinary":        {func(*harness, *connector.CloseCommand) {}, "owner release", true},
		"with a reason":   {func(_ *harness, c *connector.CloseCommand) { c.Ordinary = false }, "owner withdraw", false},
		"release refused": {func(h *harness, _ *connector.CloseCommand) { h.owner.releaseErr = errors.New("unconfirmed") }, "owner withdraw", false},
		"no participant":  {func(h *harness, _ *connector.CloseCommand) { h.service.current.participant = nil }, "owner withdraw", false},
		"uncertain start": {func(h *harness, _ *connector.CloseCommand) { h.service.current.startupUncertain = true }, "owner withdraw", false},
		"original stop fails": {func(h *harness, c *connector.CloseCommand) {
			c.OriginalStopParent, h.owner.stopErr = "parent", errors.New("store")
		}, "owner withdraw stop parent", false},
		"original stop":      {func(_ *harness, c *connector.CloseCommand) { c.OriginalStopParent = "parent" }, "owner withdraw stop parent", false},
		"endpoint unsettled": {func(h *harness, _ *connector.CloseCommand) { h.transport.closeErr = errors.New("unsettled") }, "owner withdraw", false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.open("first")
			h.calls.take()
			_, _ = h.close("close", func(c *connector.CloseCommand) { test.setup(h, c) })
			calls := h.calls.take()
			found := false
			for _, call := range calls {
				found = found || call == test.want
				if (call == "owner withdraw" || call == "owner withdraw stop parent") && call != test.want {
					t.Fatal("unexpected participant step", call)
				}
			}
			if !found {
				t.Fatal("missing", test.want, calls)
			}
			if (h.service.retained != nil) != test.retain {
				t.Fatal("retained", h.service.retained)
			}
		})
	}
}

func TestOwnerStopCloseRecordsTheRetiredOwnerOnlyWhenConfirmed(t *testing.T) {
	for _, confirmed := range []bool{true, false} {
		h := newHarness(t)
		h.open("first")
		if !confirmed {
			h.owner.confirmErr = errors.New("presentation refused")
		}
		if _, err := h.close("close", func(c *connector.CloseCommand) { c.Ordinary, c.OwnerStop = false, true }); err != nil {
			t.Fatal(err)
		}
		closed := h.service.closed
		if closed == nil || closed.ownerStopped != confirmed || closed.retired != confirmed || closed.attachment.name != "first" ||
			closed.ownerID != "owner" || closed.computerID != "computer" || closed.binding != h.binding {
			t.Fatal("closed origin", confirmed, closed)
		}
	}
}

// An acknowledgement that cannot be encoded refuses the reply; the closed
// slot stays closed and its origin is kept, but no digest can verify it.
func TestCloseWithAFailedAcknowledgementKeepsTheClosureWithoutADigest(t *testing.T) {
	h := newHarness(t)
	h.open("earlier")
	if _, err := h.service.Close(context.Background(), capabilityport.StartSessionsCloseParams{
		Command: connector.CloseCommand{
			OperationID:        "close-earlier",
			Binding:            h.binding,
			OwnerID:            "owner",
			ComputerID:         "computer",
			OriginalStopParent: "parent-earlier",
		},
		Acknowledge: func(string) (string, error) { return "digest-earlier", nil },
	}); err != nil {
		t.Fatal(err)
	}
	h.open("first")
	failed := func(string) (string, error) { return "", errors.New("encode") }
	_, err := h.service.Close(context.Background(), capabilityport.StartSessionsCloseParams{
		Command: connector.CloseCommand{
			OperationID:        "close",
			Binding:            h.binding,
			Ordinary:           true,
			OwnerID:            "owner",
			ComputerID:         "computer",
			OriginalStopParent: "parent",
		},
		Acknowledge: failed,
	})
	if !refusal.Is(err, workspace.Unavailable()) || h.service.current != nil || h.service.closed == nil || h.service.closedDigest != "" {
		t.Fatal("failed acknowledgement", err)
	}
	q := capabilityport.OriginalClose{
		ParentID:          "parent",
		OperationID:       "close",
		ReceiptDigest:     "digest-close",
		BackendGeneration: "backend",
		RuntimeID:         "runtime",
	}
	if err := h.verifyClose(q); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("verified an unacknowledged Close", err)
	}
	earlier := capabilityport.OriginalClose{
		ParentID:          "parent-earlier",
		OperationID:       "close-earlier",
		ReceiptDigest:     "digest-earlier",
		BackendGeneration: "backend",
		RuntimeID:         "runtime",
	}
	if err := h.verifyClose(earlier); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("the receipt of an earlier Close answers for this one", err)
	}
}

// A Close whose context ends while it waits for the renewal join reports
// that context error, still closes the endpoint and withdraws, and keeps the
// slot with its memoized error.
func TestCloseReportsAnUnjoinedRenewal(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	slot := h.started("stuck", func(context.Context) { <-release })
	slot.participant = nil
	t.Cleanup(func() { close(release) })
	h.calls.take()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := h.service.Close(ctx, capabilityport.StartSessionsCloseParams{
		Command: connector.CloseCommand{
			OperationID: "close",
			Binding:     h.binding,
			Ordinary:    true,
		},
		Acknowledge: func(string) (string, error) { return "", nil },
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("unjoined renewal not reported", err)
	}
	requireCalls(t, h.calls.take(), "stop restricted", "claim close", "guard close", "detach stuck", "transport close", "gate", "owner withdraw", "gate free")
	if h.service.current != slot || !slot.Closing() {
		t.Fatal("unsettled close dropped the slot")
	}
}

func TestCloseJoinsRenewalWaitingForPublicationBeforeWithdrawal(t *testing.T) {
	h := newHarness(t)
	gate := &publicationGate{
		waiting: make(chan struct{}, 1),
		calls:   h.calls,
	}
	h.service.gate = gate
	gate.mu.Lock()
	slot := h.started("poll", func(ctx context.Context) {
		_ = gate.HoldPublication(func() error {
			h.calls.add("poll")
			return ctx.Err()
		})
	})
	cancelled := make(chan struct{})
	cancel := slot.renewalCancel
	slot.renewalCancel = func() {
		cancel()
		close(cancelled)
	}
	select {
	case <-gate.waiting:
	case <-time.After(wait):
		gate.mu.Unlock()
		t.Fatal("renewal did not wait for publication")
	}
	h.calls.take()
	done := make(chan error, 1)
	go func() {
		_, err := h.close("close", func(cmd *connector.CloseCommand) {
			cmd.Ordinary = false
		})
		done <- err
	}()
	select {
	case <-cancelled:
		gate.mu.Unlock()
	case <-time.After(wait):
		gate.mu.Unlock()
		t.Fatal("Close waited for publication before cancelling the renewal")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(wait):
		t.Fatal("Close could not join the waiting renewal")
	}
	select {
	case <-slot.renewalDone:
	default:
		t.Fatal("Close returned before the renewal")
	}
	requireCalls(t, h.calls.take(), "stop restricted", "claim close", "guard close", "detach poll",
		"gate", "poll", "gate free", "transport close", "gate", "owner withdraw", "gate free",
		"approval 1", "disposition poll", "acknowledge settled")
}

func TestCloseJoinsTheRenewal(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	cancel, done := h.renewal()
	if cancel == nil || done == nil {
		t.Fatal("renewal not started")
	}
	select {
	case <-done:
		t.Fatal("renewal ended before Close")
	default:
	}
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	default:
		t.Fatal("Close returned before the renewal join")
	}
}

// Each Close keeps an origin with a sequence of its own, which is what lets a
// later recheck tell the origin it read from a successor.
func TestCloseGivesEachKeptOriginItsOwnSequence(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("first-close", nil); err != nil {
		t.Fatal(err)
	}
	first := h.service.closed.sequence
	h.open("second")
	if _, err := h.close("second-close", nil); err != nil {
		t.Fatal(err)
	}
	if second := h.service.closed.sequence; second == first {
		t.Fatal("a later Close kept the earlier origin's identity", second)
	}
}

// A journal that cannot be read holds no ordinary Close: closing only takes
// away.
func TestAnUnreadStopStatusHoldsNoClose(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	h.stop.restricted, h.stop.statusErr = true, errors.New("unreadable")
	if _, err := h.close("close", nil); err != nil || h.service.current != nil {
		t.Fatal(err)
	}
}

// The origin names the ledger the home held when the Close was asked: one
// composed while it waits for the admission is never asked for its recovery.
func TestCloseNamesTheLedgerHeldBeforeItWaits(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	asked := h.ports.ledger
	h.admission.Hold()
	var out *closeResult
	done := make(chan error, 1)
	go func() {
		var err error
		out, err = h.close("close", nil)
		done <- err
	}()
	bound, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if err := h.admission.AwaitWaiting(bound, 1); err != nil {
		t.Fatal("the Close did not wait for the held admission", err)
	}
	h.ports.ledger = &ledgerDouble{
		p:           h.ports,
		disposition: ledger.SettledLedger,
	}
	h.admission.Release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if h.service.closed.ledger != repoport.ConnectorLedger(asked) || out.Recovery != string(ledger.Unavailable) {
		t.Fatal("the origin names a ledger composed during the wait", out.Recovery)
	}
}

type gateStore struct {
	repoport.Publications
}
type gateCodec struct {
	clientport.PublicationCodec
}

// Use the real gate with virtual time. Only the effects lock and timers run.
func busyGate(t *testing.T, h *harness) *sync.Mutex {
	t.Helper()
	effects := &sync.Mutex{}
	root, err := publicationcap.New(publicationcap.Deps{
		Effects:    effects,
		Projection: &sync.RWMutex{},
		Fence:      &sync.Mutex{},
		State:      &sync.Mutex{},
		Claims: claimsStub(func(publicationcap.Gate, func() bool) (func(string) error, error) {
			return h.root.Claim, nil
		}),
		Store:    gateStore{},
		Codec:    gateCodec{},
		Identity: testPublicationIdentity(func() authority.PublicationIdentity { return authority.PublicationIdentity{} }),
		Clock:    currentClockStub(func() clock.Clock { return systemclock.System{} }),
		Timers:   systemclock.System{},
		IDs:      testIDs(func() (string, error) { return "id", nil }),
		Native:   testNative(func() bool { return false }),
	})
	if err != nil {
		t.Fatal(err)
	}
	h.service.gate = publicationcap.Session[parts]{Publications: root}
	effects.Lock()
	return effects
}

// Pause the Store reply after the commit so publication can move the revision.
type pausedStore struct {
	repoport.Participants
	revision      uint64
	participantID string
	approval      authority.Approval
	committed     chan struct{}
	resume        chan struct{}
}

func (s *pausedStore) ReadApprovalStatus(context.Context) (repoport.ApprovalStatus, error) {
	return repoport.ApprovalStatus{Revision: s.revision}, nil
}

func (s *pausedStore) RevokeParticipant(ctx context.Context, id string) error {
	if id != s.participantID {
		return errors.New("wrong participant")
	}
	s.participantID = ""
	s.revision++
	close(s.committed)
	<-s.resume
	return ctx.Err()
}

func (s *pausedStore) UpdateApproval(_ context.Context, params repoport.ApprovalParams) error {
	if params.Revision != s.revision {
		return errors.New("approval revision changed")
	}
	s.approval = params.Approval.Clone()
	s.revision++
	return nil
}

func TestCloseConfirmsWithdrawalAcrossApprovalPublication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		slot := h.open("first")
		store := &pausedStore{
			revision:      2,
			participantID: slot.participant.Seal.ParticipantID,
			committed:     make(chan struct{}),
			resume:        make(chan struct{}),
		}
		journal, err := grantcap.New(grantcap.Deps{
			Store:     store,
			ProfileID: "profile",
			Clock:     h.clock,
		})
		if err != nil {
			t.Fatal(err)
		}
		h.owner.onRevoke = func(ctx context.Context) error {
			return journal.WithdrawConnector(ctx, slot.participant.Seal.ParticipantID)
		}
		effects := busyGate(t, h)
		done := make(chan error, 1)
		go func() {
			_, err := h.close("close", func(cmd *connector.CloseCommand) { cmd.Ordinary = false })
			done <- err
		}()
		synctest.Wait()
		select {
		case <-store.committed:
			t.Fatal("withdrawal skipped the busy gate")
		default:
		}
		<-store.committed
		effects.Unlock()
		renewed := h.ports.approval.Clone()
		renewed.ExpiresAt = renewed.ExpiresAt.Add(time.Minute)
		err = h.service.gate.HoldPublication(func() error {
			return store.UpdateApproval(t.Context(), repoport.ApprovalParams{
				Revision: 3,
				Approval: renewed,
			})
		})
		close(store.resume)
		if closeErr := <-done; err != nil || closeErr != nil || h.service.closedDigest != "digest-close" {
			t.Fatal("publication or close failed", err, closeErr)
		}
		if store.participantID != "" || store.revision != 4 {
			t.Fatal("withdrawal or approval missing", store.participantID, store.revision)
		}
		h.ports.approval = store.approval
		if _, err := h.openWith(h.openCommand("next")); err != nil {
			t.Fatal("next open failed", err)
		}
	})
}

func TestWithdrawalOutlivesCallerWaitingForPublication(t *testing.T) {
	for _, path := range []string{"ordinary", "original stop", "retained shutdown"} {
		t.Run(path, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.open("first")
				cmd := connector.CloseCommand{
					OperationID: "close",
					Binding:     h.binding,
					Ordinary:    true,
				}
				switch path {
				case "ordinary":
					h.owner.releaseErr = errors.New("release refused")
				case "original stop":
					cmd.OriginalStopParent = "parent"
				case "retained shutdown":
					if _, err := h.close("clean", nil); err != nil {
						t.Fatal(err)
					}
				}
				revoked := false
				h.root.onWithdraw = func() { revoked = true }
				h.owner.onRevoke = func(ctx context.Context) error {
					if err := ctx.Err(); err != nil {
						return err
					}
					revoked = true
					return nil
				}
				effects := busyGate(t, h)
				defer effects.Unlock()
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				start := time.Now()
				defer cancel()
				done := make(chan error, 1)
				go func() {
					if path == "retained shutdown" {
						done <- h.service.Shutdown(ctx)
						return
					}
					_, err := h.service.Close(ctx, capabilityport.StartSessionsCloseParams{
						Command:     cmd,
						Acknowledge: func(string) (string, error) { return "digest", nil },
					})
					done <- err
				}()
				<-ctx.Done()
				select {
				case err := <-done:
					t.Fatal("withdrawal skipped the busy gate", err)
				default:
				}
				if err := <-done; err != nil || !revoked || time.Since(start) != 2*time.Second {
					t.Fatal("caller deadline cost the withdrawal", err, time.Since(start))
				}
			})
		})
	}
}

func (parts) RenewalScopes() *publicationcap.Renewals {
	return nil
}
