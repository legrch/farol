package connector_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/services/connector"
	check "github.com/legrch/farol/modules/computer/domain/connector"
)

// One retained attempt; every advance records the requested phase. No journal,
// browser or native qualification.
type checkStoreDouble struct {
	entry    check.Entry
	replayed bool
	verify   error
}

func (d *checkStoreDouble) ClaimConnectionCheck(_ context.Context, request check.Request) (check.Entry, bool, error) {
	d.entry = check.Entry{Request: request, Phase: check.Claimed}
	return d.entry, true, nil
}
func (d *checkStoreDouble) PrepareConnectionCheck(_ context.Context, _ string, scope check.Scope) (check.Entry, string, error) {
	d.entry.Phase, d.entry.Scope = check.Prepared, &scope
	return d.entry, "prompt", nil
}
func (d *checkStoreDouble) AdvanceConnectionCheck(_ context.Context, _ string, phase check.Phase, receipt *check.Receipt) (check.Entry, bool, error) {
	if phase == check.Verified && d.verify != nil {
		return check.Entry{}, false, d.verify
	}
	d.entry.Phase, d.entry.Receipt = phase, receipt
	return d.entry, !d.replayed, nil
}
func (d *checkStoreDouble) CheckStatus(context.Context, string) (check.Entry, bool, error) {
	return d.entry, d.entry.Phase != "", nil
}
func (d *checkStoreDouble) CheckPending(context.Context) (bool, error) { return false, nil }

type checkNativeDouble struct {
	binding         connector.ConnectionCheckBinding
	armErr, sendErr error
	armed, retired  int
	digest          string
}

func (d *checkNativeDouble) CurrentConnectionCheck(context.Context) (connector.ConnectionCheckBinding, error) {
	return d.binding, nil
}
func (d *checkNativeDouble) ArmOriginalStatusCheck(context.Context, string, string, check.Scope) error {
	d.armed++
	return d.armErr
}
func (d *checkNativeDouble) RecordOriginalStatusSend(context.Context, string, check.Scope) error {
	return d.sendErr
}
func (d *checkNativeDouble) ConfirmOriginalConnectionCheck(context.Context, string, check.Scope) (string, error) {
	return d.digest, nil
}
func (d *checkNativeDouble) RetireOriginalConnectionCheck(context.Context, string, check.Scope) error {
	d.retired++
	return nil
}

func preparedCheck(t *testing.T) (*connector.ConnectionCheckOwner, *checkStoreDouble, *checkNativeDouble) {
	t.Helper()
	store := &checkStoreDouble{}
	native := &checkNativeDouble{binding: connector.ConnectionCheckBinding{ComputerGeneration: "1", ChallengeDigest: "c", ProofDigest: "proof", ProofWorkspaceID: "work", ProofCurrent: true}}
	owner := connector.NewConnectionCheckOwner(store, native, connector.ConnectionCheckScope{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"})
	if _, first, err := owner.Claim(ctx, "parent", "fingerprint"); err != nil || !first || store.entry.Request.OwnerID != "owner" {
		t.Fatal("claim", err)
	}
	return owner, store, native
}

func statusSelection() connector.ConnectionCheckSelection {
	return connector.ConnectionCheckSelection{Mode: check.Status, AppName: "app", Model: "temporary-instant", TunnelID: "tunnel", WorkspaceID: "work", ChallengeDigest: "c", ComputerGeneration: "1", DocumentDigest: strings.Repeat("d", 64)}
}

func TestConnectionCheckPrepareTakesTheProofFromTheNativeOwner(t *testing.T) {
	owner, store, _ := preparedCheck(t)
	if _, _, err := owner.Prepare(ctx, "parent", statusSelection()); err != nil || store.entry.Scope.AttachmentDigest != "proof" {
		t.Fatal("prepare", err)
	}
	for name, change := range map[string]func(*connector.ConnectionCheckSelection){
		"foreign proof": func(s *connector.ConnectionCheckSelection) { s.AttachmentDigest = "other" },
		"nonce":         func(s *connector.ConnectionCheckSelection) { s.Challenge = "chosen" },
		"model":         func(s *connector.ConnectionCheckSelection) { s.Model = "other" },
		"generation":    func(s *connector.ConnectionCheckSelection) { s.ComputerGeneration = "2" },
	} {
		owner, store, _ := preparedCheck(t)
		selected := statusSelection()
		change(&selected)
		if _, _, err := owner.Prepare(ctx, "parent", selected); !errors.Is(err, check.ErrRefused) || store.entry.Scope != nil {
			t.Fatal(name, err)
		}
	}
}

func TestConnectionCheckArmDispatchesOnlyTheFirstIntent(t *testing.T) {
	owner, store, native := preparedCheck(t)
	if _, _, err := owner.Prepare(ctx, "parent", statusSelection()); err != nil {
		t.Fatal(err)
	}
	store.replayed = true
	if _, err := owner.Arm(ctx, "parent"); !errors.Is(err, check.ErrUnknown) || native.armed != 0 {
		t.Fatal("replayed intent armed again", err)
	}
	store.replayed, native.armErr = false, errors.New("slot lost")
	if _, err := owner.Arm(ctx, "parent"); !errors.Is(err, check.ErrUnknown) || native.armed != 1 {
		t.Fatal("failed arm was not unknown", err)
	}
}

func TestConnectionCheckUnrecordedSendEndsUnknown(t *testing.T) {
	owner, store, native := preparedCheck(t)
	if _, _, err := owner.Prepare(ctx, "parent", statusSelection()); err != nil {
		t.Fatal(err)
	}
	native.sendErr = errors.New("slot closed")
	_, err := owner.RetainSend(ctx, "parent", true)
	if !errors.Is(err, check.ErrUnknown) || !errors.Is(err, check.ErrSendUnrecorded) || store.entry.Phase != check.OutcomeUnknown {
		t.Fatal(store.entry.Phase, err)
	}
}

func TestConnectionCheckConfirmRetiresOnlyAVerifiedReceipt(t *testing.T) {
	owner, store, native := preparedCheck(t)
	if _, _, err := owner.Prepare(ctx, "parent", statusSelection()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Confirm(ctx, "parent"); !errors.Is(err, check.ErrRefused) {
		t.Fatal("unsent check confirmed", err)
	}
	if _, err := owner.RetainSend(ctx, "parent", true); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Confirm(ctx, "parent"); !errors.Is(err, check.ErrUnknown) || native.retired != 0 {
		t.Fatal("missing proof", err)
	}
	native.digest, store.verify = "receipt", errors.New("receipt ACK lost")
	if _, err := owner.Confirm(ctx, "parent"); err == nil || native.retired != 0 {
		t.Fatal("unrecorded receipt released the slot", err)
	}
	store.verify = nil
	if !owner.ReceiptAvailable(ctx, "parent") || store.entry.Phase != check.SendAcknowledged {
		t.Fatal("observation changed the attempt")
	}
	entry, err := owner.Confirm(ctx, "parent")
	if err != nil || entry.Phase != check.Verified || entry.Receipt.Digest != "receipt" || native.retired != 1 {
		t.Fatal(entry.Phase, err)
	}
}
