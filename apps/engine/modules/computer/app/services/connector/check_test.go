package connector_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

const (
	checkID   = "00000000-0000-4000-8000-000000000001"
	checkCall = "00000000-0000-4000-8000-000000000002"
)

var (
	checkDigest = strings.Repeat("d", 64)
	scopeDigest = strings.Repeat("c", 64)
	scopes      = &digestDouble{}
)

// digestDouble answers one fixed scope digest and keeps what it was asked.
type digestDouble struct {
	input client.ConnectionCheckScopeInput
	err   error
}

func (d *digestDouble) ScopeDigest(in client.ConnectionCheckScopeInput) (string, error) {
	d.input = in
	return scopeDigest, d.err
}

// checkStoreDouble keeps the domain's own journal in memory, so every
// transition the Access Store refuses is refused here too. verify fails the
// write of a receipt. It qualifies no file, lock or fuse.
type checkStoreDouble struct {
	journal check.Journal
	verify  error
}

func (d *checkStoreDouble) entry() check.Entry { return d.of(checkID) }
func (d *checkStoreDouble) of(id string) check.Entry {
	entry, _ := d.journal.Find(id)
	return entry
}
func (d *checkStoreDouble) ClaimConnectionCheck(_ context.Context, request check.Request) (check.Entry, bool, error) {
	next, first, err := d.journal.Begin(request)
	if err != nil {
		return check.Entry{}, false, err
	}
	d.journal = next
	return d.of(request.OperationID), first, nil
}
func (d *checkStoreDouble) PrepareConnectionCheck(_ context.Context, id string, scope check.Scope) (check.Entry, string, error) {
	prompt := check.Prompt(scope)
	scope.PromptDigest = checkDigest
	if scope.Mode == check.Status {
		scope.CheckID = checkCall
	}
	next := d.of(id)
	next.Phase, next.Scope = check.Prepared, &scope
	updated, err := d.journal.Advance(id, next)
	if err != nil {
		return check.Entry{}, "", err
	}
	d.journal = updated
	return next, prompt, nil
}
func (d *checkStoreDouble) AdvanceConnectionCheck(_ context.Context, id string, phase check.Phase, receipt *check.Receipt) (check.Entry, bool, error) {
	next := d.of(id)
	next.Phase, next.Receipt = phase, receipt
	updated, err := d.journal.Advance(id, next)
	if err == nil && phase == check.Verified {
		err = d.verify
	}
	if err != nil {
		return check.Entry{}, false, err
	}
	d.journal = updated
	return next, phase == check.DispatchIntent, nil
}
func (d *checkStoreDouble) CheckStatus(_ context.Context, id string) (check.Entry, bool, error) {
	entry, ok := d.journal.Find(id)
	return entry, ok, nil
}
func (d *checkStoreDouble) CheckPending(context.Context) (bool, error) {
	return d.journal.Pending(), nil
}

type checkNativeDouble struct {
	binding         connector.ConnectionCheckBinding
	armErr, sendErr error
	armed, retired  int
	digest          string
	// arming runs while the native arms and retiring while it retires.
	arming, retiring func()
	// silent makes the native unable to say what it holds.
	silent error
}

func (d *checkNativeDouble) CurrentConnectionCheck(context.Context) (connector.ConnectionCheckBinding, error) {
	return d.binding, d.silent
}
func (d *checkNativeDouble) ArmOriginalStatusCheck(context.Context, string, string, check.Scope) error {
	d.armed++
	if d.arming != nil {
		d.arming()
	}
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
	if d.retiring != nil {
		d.retiring()
	}
	return nil
}

func claimedCheck(t *testing.T) (*connector.ConnectionCheckOwner, *checkStoreDouble, *checkNativeDouble) {
	t.Helper()
	store := &checkStoreDouble{journal: check.Journal{Entries: []check.Entry{}}}
	native := &checkNativeDouble{binding: connector.ConnectionCheckBinding{BuildID: checkDigest, BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "1", ComputerGeneration: "1", ChallengeDigest: checkDigest, ProofDigest: strings.Repeat("a", 64), ProofWorkspaceID: "work", ProofCurrent: true}}
	owner := connector.NewConnectionCheckOwner(store, native, scopes, connector.ConnectionCheckScope{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"})
	if _, first, err := owner.Claim(ctx, checkID, checkDigest); err != nil || !first || store.entry().Request.OwnerID != "owner" {
		t.Fatal("claim", err)
	}
	return owner, store, native
}

func preparedCheck(t *testing.T) (*connector.ConnectionCheckOwner, *checkStoreDouble, *checkNativeDouble) {
	t.Helper()
	owner, store, native := claimedCheck(t)
	if _, _, err := owner.Prepare(ctx, checkID, statusSelection()); err != nil {
		t.Fatal("prepare", err)
	}
	return owner, store, native
}

func armedCheck(t *testing.T) (*connector.ConnectionCheckOwner, *checkStoreDouble, *checkNativeDouble) {
	t.Helper()
	owner, store, native := preparedCheck(t)
	if entry, err := owner.Arm(ctx, checkID); err != nil || entry.Phase != check.DispatchIntent || native.armed != 1 {
		t.Fatal("arm", entry.Phase, err)
	}
	return owner, store, native
}

func statusSelection() connector.ConnectionCheckSelection {
	return connector.ConnectionCheckSelection{Mode: check.Status, AppName: "app", Model: "temporary-instant", TunnelID: "tunnel", WorkspaceID: "work", ChallengeDigest: checkDigest, ComputerGeneration: "1", DocumentDigest: checkDigest}
}

func TestConnectionCheckPrepareTakesTheProofFromTheNativeOwner(t *testing.T) {
	if _, store, native := preparedCheck(t); store.entry().Scope.AttachmentDigest != native.binding.ProofDigest {
		t.Fatal("prepared without the native proof")
	}
	for name, change := range map[string]func(*connector.ConnectionCheckSelection){
		"foreign proof": func(s *connector.ConnectionCheckSelection) { s.AttachmentDigest = strings.Repeat("b", 64) },
		"nonce":         func(s *connector.ConnectionCheckSelection) { s.Challenge = "chosen" },
		"model":         func(s *connector.ConnectionCheckSelection) { s.Model = "other" },
		"generation":    func(s *connector.ConnectionCheckSelection) { s.ComputerGeneration = "2" },
	} {
		owner, store, _ := claimedCheck(t)
		selected := statusSelection()
		change(&selected)
		if _, _, err := owner.Prepare(ctx, checkID, selected); !errors.Is(err, check.ErrRefused) || store.entry().Phase != check.Claimed {
			t.Fatal(name, err)
		}
	}
}

func TestConnectionCheckArmDispatchesOnlyTheFirstIntent(t *testing.T) {
	owner, store, native := armedCheck(t)
	if _, err := owner.Arm(ctx, checkID); !errors.Is(err, check.ErrUnknown) || native.armed != 1 || store.entry().Phase != check.DispatchIntent {
		t.Fatal("repeated intent armed again", native.armed, err)
	}
}

func TestConnectionCheckFailedArmIsUnknown(t *testing.T) {
	owner, store, native := preparedCheck(t)
	native.armErr = errors.New("slot lost")
	if _, err := owner.Arm(ctx, checkID); !errors.Is(err, check.ErrUnknown) || native.armed != 1 || store.entry().Phase != check.DispatchIntent {
		t.Fatal("failed arm was not unknown", err)
	}
	if _, err := owner.Arm(ctx, checkID); !errors.Is(err, check.ErrUnknown) || native.armed != 1 {
		t.Fatal("failed arm was dispatched again", native.armed, err)
	}
}

func TestConnectionCheckUnrecordedSendEndsUnknown(t *testing.T) {
	owner, store, native := armedCheck(t)
	native.sendErr = errors.New("slot closed")
	_, err := owner.RetainSend(ctx, checkID, true)
	if !errors.Is(err, check.ErrUnknown) || !errors.Is(err, check.ErrSendUnrecorded) || store.entry().Phase != check.OutcomeUnknown {
		t.Fatal(store.entry().Phase, err)
	}
}

func TestConnectionCheckConfirmRetiresOnlyAVerifiedReceipt(t *testing.T) {
	owner, _, native := preparedCheck(t)
	if _, _, err := owner.Confirm(ctx, checkID); !errors.Is(err, check.ErrRefused) || native.retired != 0 {
		t.Fatal("unsent check confirmed", err)
	}
	owner, store, native := armedCheck(t)
	if _, err := owner.RetainSend(ctx, checkID, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := owner.Confirm(ctx, checkID); !errors.Is(err, check.ErrUnknown) || native.retired != 0 {
		t.Fatal("missing proof", err)
	}
	native.digest = strings.Repeat("e", 64)
	if !owner.ReceiptAvailable(ctx, checkID) || store.entry().Phase != check.SendAcknowledged {
		t.Fatal("observation changed the attempt")
	}
	entry, _, err := owner.Confirm(ctx, checkID)
	if err != nil || entry.Phase != check.Verified || entry.Receipt.Digest != native.digest || native.retired != 1 {
		t.Fatal(entry.Phase, err)
	}
}

func TestConnectionCheckUnrecordedReceiptKeepsTheSlot(t *testing.T) {
	owner, store, native := armedCheck(t)
	if _, err := owner.RetainSend(ctx, checkID, true); err != nil {
		t.Fatal(err)
	}
	native.digest, store.verify = strings.Repeat("e", 64), errors.New("receipt ACK lost")
	if _, _, err := owner.Confirm(ctx, checkID); err == nil || native.retired != 0 || store.entry().Phase != check.SendAcknowledged {
		t.Fatal("unrecorded receipt released the slot", err)
	}
}

// The digester receives the claimed request, the selection with the native
// proof filled in and the native binding; its answer is the stored digest, and
// its failure refuses before the store prepares anything.
func TestConnectionCheckPrepareDigestsTheOriginalScope(t *testing.T) {
	owner, store, native := claimedCheck(t)
	if _, _, err := owner.Prepare(ctx, checkID, statusSelection()); err != nil {
		t.Fatal(err)
	}
	want := statusSelection()
	want.AttachmentDigest = native.binding.ProofDigest
	if got := scopes.input; got.Request != store.entry().Request || got.Selected != want || got.Native != native.binding {
		t.Fatalf("digested another scope %+v", got)
	}
	if got := store.entry().Scope.ScopeDigest; got != scopeDigest {
		t.Fatal("stored another digest", got)
	}
	store = &checkStoreDouble{journal: check.Journal{Entries: []check.Entry{}}}
	failing := connector.NewConnectionCheckOwner(store, native, &digestDouble{err: errors.New("digest")}, connector.ConnectionCheckScope{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"})
	if _, _, err := failing.Claim(ctx, checkID, checkDigest); err != nil {
		t.Fatal(err)
	}
	if _, _, err := failing.Prepare(ctx, checkID, statusSelection()); err != check.ErrRefused || store.entry().Scope != nil {
		t.Fatal("prepared without a digest", err)
	}
}
