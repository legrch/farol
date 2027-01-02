package session

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// recoveryOrigin is a closed slot whose recovery the harness's consent and
// ledger allow.
func (h *harness) recoveryOrigin() clientport.ConnectorRecoveryOrigin {
	h.t.Helper()
	h.closeForRecovery()
	return h.service.closed.recovery()
}

func TestRecoveryChecksTheLaunchApproval(t *testing.T) {
	for _, client := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		t.Run(string(client), func(t *testing.T) {
			for _, change := range []string{"expiry", "folder evidence", "narrower", "disabled"} {
				t.Run(change, func(t *testing.T) {
					h := keptSession(t, client, false)
					before := h.ports.approval.Clone()
					changeApproval(h, change)
					_, err := h.openWith(h.recoveryCommand())
					log := h.calls.take()
					if change == "expiry" {
						if err != nil || countOf(log, "publish*") != 1 {
							t.Fatal("renewal refused", err, log)
						}
						return
					}
					if !errors.As(err, new(*domain.WorkspaceFailure)) || unknownPublication(err) || h.service.current != nil || h.service.closed == nil ||
						!h.service.closed.consumed || h.ports.ledger.reserved != "" ||
						slices.Contains(log, "reserve runtime*") || slices.Contains(log, "publish*") || slices.Contains(log, "resume*") {
						t.Fatal("changed approval reached recovery", err, log)
					}
					if got := h.service.recoveryDisposition(t.Context(), h.service.closed.recovery(), false); got != "authority_unknown" {
						t.Fatal("lost the unknown disposition", got)
					}
					h.ports.approval = before
					h.ports.withdrawn = false
					h.calls.take()
					if _, err := h.openWith(h.recoveryCommand()); !errors.As(err, new(*domain.WorkspaceFailure)) || len(h.calls.take()) != 0 {
						t.Fatal("retried the consumed recovery", err)
					}
				})
			}
			t.Run("changed during reservation", func(t *testing.T) {
				h := keptSession(t, client, false)
				h.ports.ledger.onCheck = func(int) {
					changeApproval(h, "folder evidence")
				}
				_, err := h.openWith(h.recoveryCommand())
				log := h.calls.take()
				if !unknownPublication(err) || h.ports.ledger.reserved != "" || countOf(log, "publish*") != 1 ||
					countOf(log, "start opened recovered*") != 0 || countOf(log, "release recovery") != 1 {
					t.Fatal("late policy change exposed an endpoint or lost uncertainty", err, log)
				}
			})
		})
	}
}

func TestRecoveryReservationBelongsToTheSessionClient(t *testing.T) {
	original := newHarness(t)
	local := newHarnessWith(t, localSession)
	local.ports.ledger = original.ports.ledger
	origin := original.recoveryOrigin()
	local.closeForRecovery()
	ctx := t.Context()
	if err := original.service.reserveRecovery(ctx, origin); err != nil {
		t.Fatal(err)
	}
	if err := local.service.recheckRecovery(ctx, origin); !errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("another client used the reservation", err)
	}
	if _, err := local.openWith(local.recoveryCommand()); !errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("another client opened over the reservation", err)
	}
	if err := original.service.recheckRecovery(ctx, origin); err != nil {
		t.Fatal("the original reservation was lost", err)
	}
	original.ports.ledger.ReleaseRecovery(identity.ChatGPT)
	local.closeForRecovery()
	if _, err := local.openWith(local.recoveryCommand()); err != nil {
		t.Fatal(err)
	}
	if original.ports.ledger.reserved != "" {
		t.Fatal("the local session left its reservation behind")
	}
}

// A recovery's steps read the consent under its hold and only then ask the
// ledger. None of them takes the publication gate.
func TestRecoveryStepsReadConsentBeforeTheLedger(t *testing.T) {
	h := newHarness(t)
	origin := h.recoveryOrigin()
	if err := h.service.reserveRecovery(context.Background(), origin); err != nil {
		t.Fatal(err)
	}
	if err := h.service.recheckRecovery(context.Background(), origin); err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "approval 1", "reserve runtime", "approval 1", "check 1 runtime")
	if got := h.service.recoveryDisposition(context.Background(), origin, false); got != "unavailable" {
		t.Fatal("an unreserved view of a reserved ledger", got)
	}
	h.ports.ledger.ReleaseRecovery(identity.ChatGPT)
	if got := h.service.recoveryDisposition(context.Background(), origin, false); got != "settled" {
		t.Fatal(got)
	}
	h.clock.now = h.ports.approval.ExpiresAt
	if err := h.service.recheckRecovery(context.Background(), origin); !errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("the constructor's clock was not read", err)
	}
}

// Consent is judged before the ledger: the backend lifetime, the exact
// identity of the closed slot and, under its hold, a current approval of the
// publication's generation that has not expired. Anything else classifies the
// recovery as unknown authority, reserves nothing and never asks the ledger.
func TestRecoveryNeedsCurrentAuthorityBeforeTheLedger(t *testing.T) {
	for name, arrange := range map[string]func(*harness, *clientport.ConnectorRecoveryOrigin){
		"ended lifetime": func(h *harness, _ *clientport.ConnectorRecoveryOrigin) { h.service.cancel.CancelLifetime() },
		"origin owner":   func(_ *harness, o *clientport.ConnectorRecoveryOrigin) { o.OwnerID = "other" },
		"origin computer": func(_ *harness, o *clientport.ConnectorRecoveryOrigin) {
			o.ComputerID = "other"
		},
		"profile":            func(h *harness, _ *clientport.ConnectorRecoveryOrigin) { h.ports.identity.ProfileID = "other" },
		"backend":            func(h *harness, _ *clientport.ConnectorRecoveryOrigin) { h.ports.identity.BackendGeneration = "other" },
		"build":              func(h *harness, _ *clientport.ConnectorRecoveryOrigin) { h.ports.identity.BuildID = "other" },
		"not current":        func(h *harness, _ *clientport.ConnectorRecoveryOrigin) { h.ports.approvalErr = errors.New("withdrawn") },
		"approval withdrawn": func(h *harness, _ *clientport.ConnectorRecoveryOrigin) { h.ports.withdrawn = true },
		"generation":         func(h *harness, _ *clientport.ConnectorRecoveryOrigin) { h.ports.approval.Generation++ },
		"expired":            func(h *harness, _ *clientport.ConnectorRecoveryOrigin) { h.clock.now = h.ports.approval.ExpiresAt },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			origin := h.recoveryOrigin()
			arrange(h, &origin)
			if got := h.service.recoveryDisposition(context.Background(), origin, false); got != "authority_unknown" {
				t.Fatal(got)
			}
			if err := h.service.reserveRecovery(context.Background(), origin); !errors.As(err, new(*domain.WorkspaceFailure)) {
				t.Fatal(err)
			}
			if err := h.service.recheckRecovery(context.Background(), origin); !errors.As(err, new(*domain.WorkspaceFailure)) {
				t.Fatal(err)
			}
			for _, entry := range h.calls.take() {
				if entry != "approval 1" {
					t.Fatal("the ledger was asked without authority", entry)
				}
			}
		})
	}
	h := newHarness(t)
	origin := h.recoveryOrigin()
	h.clock.now = h.ports.approval.ExpiresAt.Add(-time.Millisecond)
	if err := h.service.reserveRecovery(context.Background(), origin); err != nil {
		t.Fatal("consent refused before its expiry", err)
	}
	requireCalls(t, h.calls.take(), "approval 1", "reserve runtime")
}

// Only the very ledger the Close named is asked: a replacement, another one at
// the Close or none leaves the recovery unavailable.
func TestRecoveryAsksOnlyTheOriginalLedger(t *testing.T) {
	for name, arrange := range map[string]func(*harness, *clientport.ConnectorRecoveryOrigin){
		"replaced":       func(h *harness, _ *clientport.ConnectorRecoveryOrigin) { h.ports.ledger = &ledgerDouble{p: h.ports} },
		"none now":       func(h *harness, _ *clientport.ConnectorRecoveryOrigin) { h.ports.ledger = nil },
		"none at Close":  func(_ *harness, o *clientport.ConnectorRecoveryOrigin) { o.Ledger = nil },
		"none both ways": func(h *harness, o *clientport.ConnectorRecoveryOrigin) { h.ports.ledger, o.Ledger = nil, nil },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			origin := h.recoveryOrigin()
			arrange(h, &origin)
			if got := h.service.recoveryDisposition(context.Background(), origin, false); got != string(ledger.Unavailable) {
				t.Fatal(got)
			}
			if err := h.service.reserveRecovery(context.Background(), origin); !errors.As(err, new(*domain.WorkspaceFailure)) {
				t.Fatal(err)
			}
			requireCalls(t, h.calls.take(), "approval 1", "approval 1")
		})
	}
}

// The ledger's answer is passed on; its failure is unavailable. A reservation
// needs a positive answer and a recheck a settled ledger, asked as the holder
// of the reservation.
func TestRecoveryLedgerAnswers(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	origin := h.recoveryOrigin()
	h.ports.ledger.disposition = ledger.PendingOperation
	if got := h.service.recoveryDisposition(ctx, origin, false); got != string(ledger.PendingOperation) {
		t.Fatal(got)
	}
	h.ports.ledger.err = errors.New("ledger")
	if got := h.service.recoveryDisposition(ctx, origin, false); got != string(ledger.Unavailable) {
		t.Fatal(got)
	}
	if err := h.service.recheckRecovery(ctx, origin); !errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("a failed recheck passed", err)
	}
	h.ports.ledger.err = nil
	h.ports.unreserved = true
	if err := h.service.reserveRecovery(ctx, origin); !errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("an unreserved ledger was taken", err)
	}
	h.ports.unreserved, h.ports.reserveErr = false, errors.New("ledger")
	if err := h.service.reserveRecovery(ctx, origin); !errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("a failed reservation was taken", err)
	}
	h.ports.reserveErr = nil
	if err := h.service.recheckRecovery(ctx, origin); !errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("a recheck passed without the reservation", err)
	}
	if err := h.service.reserveRecovery(ctx, origin); err != nil {
		t.Fatal(err)
	}
	h.calls.take()
	if err := h.service.recheckRecovery(ctx, origin); err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "approval 1", "check 3 runtime")
	if err := h.service.checkRecovery(ctx, &closedSlot[parts]{
		binding:     identity.Binding{},
		publication: origin.Publication,
	}); !errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("another origin passed the recheck", err)
	}
	if err := h.service.checkRecovery(ctx, nil); err != nil {
		t.Fatal("an ordinary Open has nothing to recheck", err)
	}
}
