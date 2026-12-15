package emptyrecovery

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

func (h *harness) prepare(t *testing.T, host func(port.HandoffPublication) (port.HandoffPublication, error)) (*PrepareResult, error) {
	t.Helper()
	return h.service().Prepare(context.Background(), PrepareCommand{Input: input(), Host: func(p port.HandoffPublication) (port.HandoffPublication, error) {
		h.record("host")
		return host(p)
	}})
}

// owners is the fresh-owner sequence inside the held claims, up to the host.
var owners = sequence("preserve", "handoff verify", "lifecycle verify", "results verify", "journal", "results store", "retire", "handoff store", "capture", "host")

// release closes the fresh owners in reverse, rechecks the preserved evidence
// and releases every claim.
var release = join(sequence("handoff store close", "results store close", "journal close", "preserved verify"), claimsClose)

func TestPrepareAcknowledgesOnlyAfterTheExactHostAcknowledgement(t *testing.T) {
	h := &harness{}
	result, err := h.prepare(t, func(p port.HandoffPublication) (port.HandoffPublication, error) { return p, nil })
	if err != nil || result == nil {
		t.Fatalf("Prepare = %v, %v", result, err)
	}
	requireEvents(t, h, join(claimsOpen, recheck(), owners, sequence("acknowledge"), release))
	want := port.RecoveryAcknowledgement{HandoffID: "handoff", ReceiptDigest: "0700000000000000000000000000000000000000000000000000000000000000", AckDigest: "0900000000000000000000000000000000000000000000000000000000000000"}
	if result.Acknowledgement != want {
		t.Fatalf("acknowledgement = %+v", result.Acknowledgement)
	}
}

func TestPrepareNeverDeliversAMissingOrCrossedAcknowledgement(t *testing.T) {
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
				t.Fatalf("Prepare = %v, %v", result, err)
			}
			if name == "missing" && !errors.Is(err, missing) {
				t.Fatalf("the host's error is lost: %v", err)
			}
			requireEvents(t, h, join(claimsOpen, recheck(), owners, sequence("fence"), release))
		})
	}
}

func TestPrepareRefusesWithoutAHost(t *testing.T) {
	h := &harness{}
	if result, err := h.service().Prepare(context.Background(), PrepareCommand{Input: input()}); err != handoff.Invalid || result != nil || len(h.events) != 0 {
		t.Fatalf("Prepare = %v, %v after %v", result, err, h.events)
	}
}

func TestPrepareKeepsThePreservationFailureAndNeverClaimsAnOwner(t *testing.T) {
	failure := errors.New("intent exists")
	h := &harness{fail: map[string]error{"preserve": failure}}
	result, err := h.prepare(t, func(p port.HandoffPublication) (port.HandoffPublication, error) { t.Fatal("published"); return p, nil })
	if result != nil || !errors.Is(err, failure) || errors.Is(err, handoff.Unknown) {
		t.Fatalf("Prepare = %v, %v", result, err)
	}
	requireEvents(t, h, join(claimsOpen, recheck(), sequence("preserve"), recheck(), claimsClose))
}

func TestPrepareTurnsEveryLaterFailureUnknown(t *testing.T) {
	failure := errors.New("retire failed")
	h := &harness{fail: map[string]error{"retire": failure}}
	result, err := h.prepare(t, func(p port.HandoffPublication) (port.HandoffPublication, error) { t.Fatal("published"); return p, nil })
	if result != nil || !errors.Is(err, failure) || !errors.Is(err, handoff.Unknown) {
		t.Fatalf("Prepare = %v, %v", result, err)
	}
	requireEvents(t, h, join(claimsOpen, recheck(), sequence("preserve", "handoff verify", "lifecycle verify", "results verify", "journal", "results store", "retire", "results store close", "journal close", "preserved verify"), claimsClose))
}
