package preservation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

func (h *harness) prepare(t *testing.T, host func(port.HandoffPublication) (port.HandoffPublication, error)) (*PreserveResult, error) {
	t.Helper()
	return h.service().Preserve(bounded(t), PreserveCommand{Input: input(), Host: func(p port.HandoffPublication) (port.HandoffPublication, error) {
		h.record("host")
		return host(p)
	}})
}

// owners is the preservation and fresh-owner sequence inside the held claims,
// up to the host.
var owners = sequence("preserve", "handoff verify", "lifecycle verify", "results verify", "handoff verify", "lifecycle verify", "results verify", "inventory verify", "journal", "results store", "retire", "handoff store", "capture", "host")

// release closes the fresh owners in reverse, rechecks the preserved evidence
// and its inventory, and releases every claim.
var release = join(sequence("handoff store close", "results store close", "journal close", "preserved verify", "preserved inventory verify"), claimsClose)

func TestPreserveAcknowledgesOnlyAfterTheExactHostAcknowledgement(t *testing.T) {
	h := &harness{}
	result, err := h.prepare(t, func(p port.HandoffPublication) (port.HandoffPublication, error) { return p, nil })
	if err != nil || result == nil {
		t.Fatalf("Preserve = %v, %v", result, err)
	}
	requireEvents(t, h, join(claimsOpen, recheck(), owners, sequence("acknowledge"), release))
	want := port.RecoveryAcknowledgement{HandoffID: "handoff", ReceiptDigest: "0700000000000000000000000000000000000000000000000000000000000000", AckDigest: "0900000000000000000000000000000000000000000000000000000000000000"}
	if result.Acknowledgement != want {
		t.Fatalf("acknowledgement = %+v", result.Acknowledgement)
	}
}

func TestPreserveNeverDeliversAMissingOrCrossedAcknowledgement(t *testing.T) {
	missing := errors.New("no acknowledgement line")
	crossed := publication
	crossed.ReceiptDigest[0]++
	for name, host := range map[string]func(port.HandoffPublication) (port.HandoffPublication, error){
		"missing": func(port.HandoffPublication) (port.HandoffPublication, error) {
			return port.HandoffPublication{}, missing
		},
		"crossed": func(port.HandoffPublication) (port.HandoffPublication, error) { return crossed, nil },
		"empty":   func(port.HandoffPublication) (port.HandoffPublication, error) { return port.HandoffPublication{}, nil },
		"unknown": func(port.HandoffPublication) (port.HandoffPublication, error) {
			return port.HandoffPublication{}, handoff.Unknown
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := &harness{}
			result, err := h.prepare(t, host)
			if result != nil || !errors.Is(err, handoff.Unknown) {
				t.Fatalf("Preserve = %v, %v", result, err)
			}
			if name == "missing" && !errors.Is(err, missing) {
				t.Fatalf("the host's error is lost: %v", err)
			}
			requireEvents(t, h, join(claimsOpen, recheck(), owners, sequence("fence"), release))
		})
	}
}

func TestPreserveRefusesWithoutAHostOrABudget(t *testing.T) {
	h := &harness{}
	if result, err := h.service().Preserve(bounded(t), PreserveCommand{Input: input()}); err != handoff.Invalid || result != nil || len(h.events) != 0 {
		t.Fatalf("Preserve = %v, %v after %v", result, err, h.events)
	}
	// The budget is bound before the host is checked.
	if result, err := h.service().Preserve(context.Background(), PreserveCommand{Input: input()}); err == nil || err == handoff.Invalid || result != nil || len(h.events) != 0 {
		t.Fatalf("Preserve = %v, %v after %v", result, err, h.events)
	}
}

func TestPreserveKeepsAFailureBeforeTheFirstEffectKnown(t *testing.T) {
	failure := errors.New("intent exists")
	h := &harness{fail: map[string]error{"preserve": failure}}
	result, err := h.prepare(t, func(p port.HandoffPublication) (port.HandoffPublication, error) { t.Fatal("published"); return p, nil })
	if result != nil || !errors.Is(err, failure) || errors.Is(err, handoff.Unknown) {
		t.Fatalf("Preserve = %v, %v", result, err)
	}
	requireEvents(t, h, join(claimsOpen, recheck(), sequence("preserve"), recheck(), claimsClose))
}

func TestPreserveTurnsAFailureAfterTheFirstEffectUnknown(t *testing.T) {
	failure := errors.New("rename")
	h := &harness{started: failure}
	result, err := h.prepare(t, func(p port.HandoffPublication) (port.HandoffPublication, error) { t.Fatal("published"); return p, nil })
	if result != nil || !errors.Is(err, failure) || !errors.Is(err, handoff.Unknown) {
		t.Fatalf("Preserve = %v, %v", result, err)
	}
	requireEvents(t, h, join(claimsOpen, recheck(), sequence("preserve"), recheck(), claimsClose))
}

func TestPreserveTurnsEveryLaterFailureUnknown(t *testing.T) {
	for _, step := range []string{"journal", "results store", "retire", "handoff store", "capture", "acknowledge", "journal close", "preserved verify", "preserved inventory verify"} {
		t.Run(step, func(t *testing.T) {
			failure := errors.New(step)
			h := &harness{fail: map[string]error{step: failure}}
			result, err := h.prepare(t, func(p port.HandoffPublication) (port.HandoffPublication, error) { return p, nil })
			if result != nil || !errors.Is(err, failure) || !errors.Is(err, handoff.Unknown) {
				t.Fatalf("Preserve = %v, %v", result, err)
			}
		})
	}
}

func TestPreserveRefusesASecondPreservation(t *testing.T) {
	h := &harness{}
	held := &claims{preserved: &port.RecoveryPreservation{}}
	if p, err := h.service().preserve(bounded(t), input(), port.PreservedRecoveryInspection{}, held); err != handoff.Refused || p != nil || len(h.events) != 0 {
		t.Fatalf("preserve = %v, %v after %v", p, err, h.events)
	}
	if p, err := h.service().preserve(bounded(t), input(), port.PreservedRecoveryInspection{}, nil); err != handoff.Refused || p != nil {
		t.Fatalf("preserve = %v, %v", p, err)
	}
}
