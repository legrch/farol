package check_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	checksvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/check"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorcheck "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
)

var ctx = context.Background()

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
// write of a receipt, claiming is called as a claim is written. published are the phases it was asked to write, the
// refused ones too. It qualifies no file, lock or fuse.
type checkStoreDouble struct {
	// mu guards the rest: a settlement writes beside the calls.
	mu        sync.Mutex
	journal   check.Journal
	verify    error
	published []check.Phase
	claiming  func()
}

func (d *checkStoreDouble) entry() check.Entry { return d.of(checkID) }
func (d *checkStoreDouble) of(id string) check.Entry {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, _ := d.journal.Find(id)
	return entry
}
func (d *checkStoreDouble) publications() []check.Phase {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.published)
}
func (d *checkStoreDouble) ClaimConnectionCheck(_ context.Context, request check.Request) (check.Entry, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	next, first, err := d.journal.Begin(request)
	if err != nil {
		return check.Entry{}, false, err
	}
	d.journal = next
	if d.claiming != nil {
		d.claiming()
	}
	entry, _ := next.Find(request.OperationID)
	return entry, first, nil
}
func (d *checkStoreDouble) PrepareConnectionCheck(_ context.Context, id string, scope connectorcheck.Scope) (check.Entry, string, error) {
	prompt := connectorcheck.Prompt(scope)
	scope.PromptDigest = checkDigest
	if scope.Mode == connectorcheck.Status {
		scope.CheckID = checkCall
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	next, _ := d.journal.Find(id)
	next.Phase, next.Scope = check.Prepared, &scope
	updated, err := d.journal.Advance(id, next)
	if err != nil {
		return check.Entry{}, "", err
	}
	d.journal = updated
	return next, prompt, nil
}
func (d *checkStoreDouble) AdvanceConnectionCheck(_ context.Context, id string, phase check.Phase, receipt *check.Receipt) (check.Entry, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.published = append(d.published, phase)
	next, _ := d.journal.Find(id)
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
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.journal.Find(id)
	return entry, ok, nil
}
func (d *checkStoreDouble) CheckPending(context.Context) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.journal.Pending(), nil
}

type checkNativeDouble struct {
	binding         client.ConnectionCheckBinding
	armErr, sendErr error
	armed, retired  int
	digest          string
	// arming runs while the native arms and retiring while it retires.
	arming, retiring func()
	// silent makes the native unable to say what it holds.
	silent error
	// asks counts the looks for a receipt, which fail with confirmErr.
	// confirming runs inside one and sending inside the record of a Send.
	asks       int
	confirmErr error
	confirming func(context.Context)
	sending    func()
}

func (d *checkNativeDouble) CurrentConnectionCheck(context.Context) (client.ConnectionCheckBinding, error) {
	return d.binding, d.silent
}
func (d *checkNativeDouble) ArmOriginalStatusCheck(context.Context, string, string, connectorcheck.Scope) error {
	d.armed++
	if d.arming != nil {
		d.arming()
	}
	return d.armErr
}
func (d *checkNativeDouble) RecordOriginalStatusSend(context.Context, string, connectorcheck.Scope) error {
	if d.sending != nil {
		d.sending()
	}
	return d.sendErr
}
func (d *checkNativeDouble) ConfirmOriginalConnectionCheck(ctx context.Context, _ string, _ connectorcheck.Scope) (string, error) {
	// The answer is fixed before confirming lets the test change the next one.
	d.asks++
	digest, err := d.digest, d.confirmErr
	if d.confirming != nil {
		d.confirming(ctx)
	}
	return digest, err
}
func (d *checkNativeDouble) RetireOriginalConnectionCheck(context.Context, string, connectorcheck.Scope) error {
	d.retired++
	if d.retiring != nil {
		d.retiring()
	}
	return nil
}

func claimedCheck(t *testing.T) (*checksvc.Owner, *checkStoreDouble, *checkNativeDouble) {
	t.Helper()
	store, native, slot, ready, attachments := fixtures(t)
	native.binding = client.ConnectionCheckBinding{BuildID: checkDigest, BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "1", ComputerGeneration: "1", ChallengeDigest: checkDigest, ProofDigest: strings.Repeat("a", 64), ProofWorkspaceID: "work", ProofCurrent: true}
	owner := configured(t, dependencies(store, native, slot, ready, attachments))
	if _, first, err := owner.Claim(ctx, checkID, checkDigest); err != nil || !first || store.entry().Request.OwnerID != "owner" {
		t.Fatal("claim", err)
	}
	return owner, store, native
}

func preparedCheck(t *testing.T) (*checksvc.Owner, *checkStoreDouble, *checkNativeDouble) {
	t.Helper()
	owner, store, native := claimedCheck(t)
	if _, _, err := owner.Prepare(ctx, checkID, statusSelection()); err != nil {
		t.Fatal("prepare", err)
	}
	return owner, store, native
}

func armedCheck(t *testing.T) (*checksvc.Owner, *checkStoreDouble, *checkNativeDouble) {
	t.Helper()
	owner, store, native := preparedCheck(t)
	if entry, err := owner.Arm(ctx, checkID); err != nil || entry.Phase != check.DispatchIntent || native.armed != 1 {
		t.Fatal("arm", entry.Phase, err)
	}
	return owner, store, native
}

func statusSelection() client.ConnectionCheckSelection {
	return client.ConnectionCheckSelection{Mode: connectorcheck.Status, AppName: "app", Model: "temporary-instant", TunnelID: "tunnel", WorkspaceID: "work", ChallengeDigest: checkDigest, ComputerGeneration: "1", DocumentDigest: checkDigest}
}

func TestConnectionCheckPrepareTakesTheProofFromTheNativeOwner(t *testing.T) {
	if _, store, native := preparedCheck(t); store.entry().Scope.AttachmentDigest != native.binding.ProofDigest {
		t.Fatal("prepared without the native proof")
	}
	for name, change := range map[string]func(*client.ConnectionCheckSelection){
		"foreign proof": func(s *client.ConnectionCheckSelection) { s.AttachmentDigest = strings.Repeat("b", 64) },
		"nonce":         func(s *client.ConnectionCheckSelection) { s.Challenge = "chosen" },
		"model":         func(s *client.ConnectionCheckSelection) { s.Model = "other" },
		"generation":    func(s *client.ConnectionCheckSelection) { s.ComputerGeneration = "2" },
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

// An arm that fails after its intent gave no permit: the attempt is over at
// once, and no settlement waits for it.
func TestConnectionCheckFailedArmIsUnknown(t *testing.T) {
	owner, store, native := preparedCheck(t)
	native.armErr = errors.New("slot lost")
	if _, err := owner.Arm(ctx, checkID); !errors.Is(err, check.ErrUnknown) || native.armed != 1 || store.entry().Phase != check.OutcomeUnknown {
		t.Fatal("failed arm was not unknown", store.entry().Phase, err)
	}
	if seen, err := owner.Observe(ctx, checkID); err != nil || seen.Settling || seen.Attachment != "" {
		t.Fatal("a failed arm is settled by nobody", seen, err)
	}
	if _, err := owner.Arm(ctx, checkID); !errors.Is(err, check.ErrUnknown) || native.armed != 1 {
		t.Fatal("failed arm was dispatched again", native.armed, err)
	}
}

// An arm whose caller left after the intent gave no permit either.
func TestAnArmWhoseCallerLeftIsUnknown(t *testing.T) {
	owner, store, native := preparedCheck(t)
	left, leave := context.WithCancel(context.Background())
	native.arming = leave
	if _, err := owner.Arm(left, checkID); !errors.Is(err, check.ErrUnknown) || store.entry().Phase != check.OutcomeUnknown {
		t.Fatal(store.entry().Phase, err)
	}
}

func TestDisabledOwnerRefusesChecks(t *testing.T) {
	owner := checksvc.Disabled()
	for _, op := range []step{claiming, preparing, sent, observing, refusing} {
		if err := op.call(ctx, owner); !errors.Is(err, check.ErrRefused) {
			t.Fatal(op.name, err)
		}
	}
}

func TestDisabledOwnerArmsNothing(t *testing.T) {
	_, store, native := preparedCheck(t)
	bare := checksvc.Disabled()
	if _, err := bare.Arm(ctx, checkID); !errors.Is(err, check.ErrBusy) || native.armed != 0 || len(store.publications()) != 0 {
		t.Fatal(err, native.armed, store.publications())
	}
}

func TestConnectionCheckUnrecordedSendEndsUnknown(t *testing.T) {
	owner, store, native := armedCheck(t)
	native.sendErr = errors.New("slot closed")
	_, err := owner.RecordSend(ctx, checkID)
	if !errors.Is(err, check.ErrUnknown) || !errors.Is(err, check.ErrSendUnrecorded) || store.entry().Phase != check.OutcomeUnknown {
		t.Fatal(store.entry().Phase, err)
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
	d := dependencies(store, native, &slotDouble{timers: newTimers()}, running(t), &attachDouble{store: store})
	d.Digester = &digestDouble{err: errors.New("digest")}
	failing := configured(t, d)
	if _, _, err := failing.Claim(ctx, checkID, checkDigest); err != nil {
		t.Fatal(err)
	}
	if _, _, err := failing.Prepare(ctx, checkID, statusSelection()); err != check.ErrRefused || store.entry().Scope != nil {
		t.Fatal("prepared without a digest", err)
	}
}
