package connector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Existing Access Store owns durable attempts. This pure app service selects the
// original scope and sequences ONLY short Go calls. It has no browser or
// filesystem implementation and cannot Send while an owner lock is held.
type ConnectionCheckStore interface {
	ClaimConnectionCheck(context.Context, check.Request) (check.Entry, bool, error)
	PrepareConnectionCheck(context.Context, string, check.Scope) (check.Entry, string, error)
	AdvanceConnectionCheck(context.Context, string, check.Phase, *check.Receipt) (check.Entry, bool, error)
	CheckStatus(context.Context, string) (check.Entry, bool, error)
	CheckPending(context.Context) (bool, error)
}

// The native binding and the host's selection are the values the scope
// digester covers.
type (
	ConnectionCheckBinding   = client.ConnectionCheckBinding
	ConnectionCheckSelection = client.ConnectionCheckSelection
)

type ConnectionCheckScope struct {
	ProfileID, OwnerID, ComputerID string
}
type ConnectionCheckOwner struct {
	store    ConnectionCheckStore
	native   capability.ConnectionCheckNative
	digester client.ConnectionCheckDigester
	scope    ConnectionCheckScope
	// holds is nil where no slot is composed.
	holds *checkHolds
	// readiness is nil where no settings are composed.
	readiness *CheckReadiness
	// checked is what the newest prepared check was over.
	checked checkedOver
}

func NewConnectionCheckOwner(store ConnectionCheckStore, native capability.ConnectionCheckNative, digester client.ConnectionCheckDigester, scope ConnectionCheckScope) *ConnectionCheckOwner {
	return &ConnectionCheckOwner{store: store, native: native, digester: digester, scope: scope,
		checked: checkedOver{turn: make(chan struct{}, 1), confirming: map[string]bool{}}}
}
func (o *ConnectionCheckOwner) valid() bool {
	return o != nil && o.store != nil && o.native != nil && o.digester != nil && o.scope.ProfileID != "" &&
		o.scope.OwnerID != "" && o.scope.ComputerID != ""
}
func (o *ConnectionCheckOwner) Claim(ctx context.Context, id, fingerprint string) (check.Entry, bool, error) {
	if !o.valid() || ctx == nil || ctx.Err() != nil {
		return check.Entry{}, false, check.ErrRefused
	}
	release, err := o.holds.enter("")
	if err != nil {
		return check.Entry{}, false, err
	}
	defer release()
	if err = o.begin(ctx, id); err != nil {
		return check.Entry{}, false, err
	}
	e, first, err := o.store.ClaimConnectionCheck(ctx, check.Request{
		OperationID: id, Fingerprint: fingerprint, ProfileID: o.scope.ProfileID,
		OwnerID: o.scope.OwnerID, ComputerID: o.scope.ComputerID,
	})
	// Only the claim that began an attempt holds the slot for it, and only
	// while its caller is there to take it further.
	switch {
	case err != nil || ctx.Err() != nil:
	case first:
		o.holds.keep(id, claimed)
	default:
		o.holds.ask(id)
	}
	return e, first, err
}
func (o *ConnectionCheckOwner) Observe(ctx context.Context, id string) (check.Entry, error) {
	if !o.valid() || ctx == nil || ctx.Err() != nil {
		return check.Entry{}, check.ErrRefused
	}
	e, ok, err := o.store.CheckStatus(ctx, id)
	if err != nil {
		return check.Entry{}, err
	}
	if !ok {
		return check.Entry{}, check.ErrRefused
	}
	o.holds.ask(id)
	return e, nil
}

// Prepare is called only after the browser document/draft/selection preflight.
// It does not arm or dispatch anything. The exact prompt and fresh status check
// nonce are produced by Go, stored with their digest and returned unchanged.
func (o *ConnectionCheckOwner) Prepare(ctx context.Context, id string, selected ConnectionCheckSelection) (check.Entry, string, error) {
	if !o.valid() || ctx == nil {
		return check.Entry{}, "", check.ErrRefused
	}
	release, err := o.holds.enter(id)
	if err != nil {
		return check.Entry{}, "", err
	}
	defer release()
	// The desktop takes a check it could not prepare no further.
	kept := false
	defer func() {
		if !kept {
			o.holds.fail(id, armed)
		}
	}()
	if ctx.Err() != nil {
		return check.Entry{}, "", check.ErrRefused
	}
	existing, err := o.Observe(ctx, id)
	if err != nil || existing.Phase != check.Claimed {
		return check.Entry{}, "", check.ErrRefused
	}
	current, err := o.native.CurrentConnectionCheck(ctx)
	if err != nil || current.ProofUnconfirmed || ctx.Err() != nil {
		return check.Entry{}, "", check.ErrRefused
	}
	if selected.ChallengeDigest != current.ChallengeDigest ||
		selected.ComputerGeneration == "" || selected.ComputerGeneration != current.ComputerGeneration || selected.AppName == "" ||
		len(selected.DocumentDigest) != 64 ||
		selected.Model != "temporary-instant" ||
		selected.TunnelID == "" {
		return check.Entry{}, "", check.ErrRefused
	}
	// The settings the folder is chosen from are the ones the check is over.
	var held *check.Settings
	if selected.WorkspaceID, held, err = o.readiness.folder(ctx, selected.WorkspaceID); err != nil {
		return check.Entry{}, "", check.ErrRefused
	}
	switch selected.Mode {
	case check.Status:
		if !current.ProofCurrent || current.ProofDigest == "" ||
			(selected.AttachmentDigest != "" && selected.AttachmentDigest != current.ProofDigest) ||
			selected.Challenge != "" ||
			selected.WorkspaceID != current.ProofWorkspaceID {
			return check.Entry{}, "", check.ErrRefused
		}
		// Never take the current Go proof digest from Settings or renderer.
		// The exact original native verifier is the source of this field.
		selected.AttachmentDigest = current.ProofDigest
	case check.Bootstrap:
		if current.ProofCurrent || selected.AttachmentDigest != "" ||
			selected.Challenge == "" {
			return check.Entry{}, "", check.ErrRefused
		}
		h := sha256.Sum256([]byte(selected.Challenge))
		if hex.EncodeToString(h[:]) != current.ChallengeDigest {
			return check.Entry{}, "", check.ErrRefused
		}
	default:
		return check.Entry{}, "", check.ErrRefused
	}
	digest, err := o.digester.ScopeDigest(client.ConnectionCheckScopeInput{Request: existing.Request, Selected: selected, Native: current})
	if err != nil {
		return check.Entry{}, "", check.ErrRefused
	}
	prepared, prompt, err := o.store.PrepareConnectionCheck(ctx, id, check.Scope{
		Mode:        selected.Mode,
		ScopeDigest: digest,
		BuildID:     current.BuildID, BackendGeneration: current.BackendGeneration,
		RuntimeID: current.RuntimeID, ConnectorGeneration: current.ConnectorGeneration,
		ComputerGeneration: selected.ComputerGeneration,
		TunnelID:           selected.TunnelID, AppName: selected.AppName, Model: selected.Model,
		WorkspaceID: selected.WorkspaceID, ChallengeDigest: current.ChallengeDigest,
		Challenge: selected.Challenge, AttachmentDigest: selected.AttachmentDigest,
		DocumentDigest: selected.DocumentDigest,
	})
	if err == nil && ctx.Err() == nil {
		// Ended while it was prepared: nothing was armed, and nothing will be.
		if !o.holds.keep(id, claimed) {
			return check.Entry{}, "", check.ErrRefused
		}
		kept = true
		o.freeze(id, held, selected, current)
	}
	return prepared, prompt, err
}

// Arm publishes the one original dispatch intent BEFORE permitting browser
// activation. Go owns the active checkId and arms only the matching live slot.
// A failed status arm after WAL intent leaves UNKNOWN, never a second dispatch.
func (o *ConnectionCheckOwner) Arm(ctx context.Context, id string) (check.Entry, error) {
	if !o.valid() || ctx == nil {
		return check.Entry{}, check.ErrRefused
	}
	release, err := o.holds.enter(id)
	if err != nil {
		return check.Entry{}, err
	}
	defer release()
	kept := false
	defer func() {
		if !kept {
			o.holds.fail(id, armed)
		}
	}()
	if ctx.Err() != nil {
		return check.Entry{}, check.ErrRefused
	}
	e, first, err := o.store.AdvanceConnectionCheck(ctx, id, check.DispatchIntent, nil)
	if err != nil || !first {
		return check.Entry{}, check.ErrUnknown
	}
	if e.Scope == nil {
		return check.Entry{}, check.ErrUnknown
	}
	// Both modes bind the original Go slot. Bootstrap has no status nonce;
	// its sealed challenge/verification fuse remains a distinct prerequisite.
	if err = o.native.ArmOriginalStatusCheck(ctx, id, e.Scope.CheckID, *e.Scope); err != nil {
		return check.Entry{}, check.ErrUnknown
	}
	if ctx.Err() != nil {
		return check.Entry{}, check.ErrUnknown
	}
	// Ended while it was armed: the intent is recorded, so the outcome is
	// unknown, and the desktop sends nothing for a check that did not arm.
	if !o.holds.keep(id, armed) {
		return check.Entry{}, check.ErrUnknown
	}
	kept = true
	return e, nil
}

// RetainSend records what became of the Send. No slot refuses it: the record is
// of what already happened. Only a recorded and acknowledgeable Send leaves the
// check under way.
func (o *ConnectionCheckOwner) RetainSend(ctx context.Context, id string, knownSend bool) (check.Entry, error) {
	if !o.valid() || ctx == nil {
		return check.Entry{}, check.ErrRefused
	}
	// The check goes on after a recorded Send; an unknown one, once recorded,
	// ends it.
	goes, over := false, false
	defer func() {
		switch {
		case goes:
			o.holds.reach(id, sent)
		case over:
			o.holds.end(id)
		default:
			o.holds.fail(id, sent)
		}
	}()
	if ctx.Err() != nil {
		return check.Entry{}, check.ErrRefused
	}
	phase := check.OutcomeUnknown
	if knownSend {
		phase = check.SendAcknowledged
	}
	e, _, err := o.store.AdvanceConnectionCheck(ctx, id, phase, nil)
	if err != nil && o.holds.ended(id) {
		return check.Entry{}, check.ErrUnknown
	}
	if err != nil || !knownSend || e.Scope == nil {
		over = err == nil
		return e, err
	}
	// Only a durably recorded Send lets an argument-free status call count for
	// this check. If the slot cannot record it (closing, restarted, re-armed or
	// a cancelled call), no call can acknowledge this check any more: end it
	// unknown now, with a classified reason, rather than leave it to time out.
	// It is never re-sent and never verified. A failed settle leaves the
	// recorded Send, which the next owner check settles as unknown.
	if err = o.native.RecordOriginalStatusSend(ctx, id, *e.Scope); err != nil {
		_, _, _ = o.store.AdvanceConnectionCheck(ctx, id, check.OutcomeUnknown, nil)
		over = true
		return check.Entry{}, errors.Join(check.ErrUnknown, check.ErrSendUnrecorded)
	}
	goes = true
	return e, nil
}
func (o *ConnectionCheckOwner) RefuseBeforeDispatch(ctx context.Context, id string) (check.Entry, error) {
	if !o.valid() || ctx == nil {
		return check.Entry{}, check.ErrRefused
	}
	// A refusal which succeeds or fails ends a check that was not armed.
	defer o.holds.fail(id, armed)
	if ctx.Err() != nil {
		return check.Entry{}, check.ErrRefused
	}
	e, _, err := o.store.AdvanceConnectionCheck(ctx, id, check.RefusedBeforeSend, nil)
	return e, err
}

// A sent result is not verification. Only the retained Go connector owner can
// supply an exact matching current proof (status nonce or original challenge).
// A verified check then has its attachment recorded, and the answer says what
// became of that record, which changes nothing of the verified attempt.
func (o *ConnectionCheckOwner) Confirm(ctx context.Context, id string) (check.Entry, check.AttachmentRecord, error) {
	if !o.valid() || ctx == nil {
		return check.Entry{}, "", check.ErrRefused
	}
	if !o.checked.confirm(id) {
		return check.Entry{}, "", check.ErrRefused
	}
	// The desktop asks once: whatever the answer, the check is over.
	defer o.holds.end(id)
	defer o.checked.drop(id)
	if ctx.Err() != nil {
		return check.Entry{}, "", check.ErrRefused
	}
	entry, err := o.confirm(ctx, id)
	if err != nil {
		// The owner's Stop or removal ended it: what became of its Send is unknown.
		if o.holds.ended(id) {
			return check.Entry{}, "", check.ErrUnknown
		}
		return entry, "", err
	}
	// The verified attempt is durable: a caller who left does not lose its record.
	return entry, o.record(context.WithoutCancel(ctx), id), nil
}

func (o *ConnectionCheckOwner) confirm(ctx context.Context, id string) (check.Entry, error) {
	e, err := o.Observe(ctx, id)
	if err != nil || (e.Phase != check.SendAcknowledged && e.Phase != check.DispatchIntent) || e.Scope == nil {
		return check.Entry{}, check.ErrRefused
	}
	digest, err := o.native.ConfirmOriginalConnectionCheck(ctx, id, *e.Scope)
	if err != nil || digest == "" || ctx.Err() != nil {
		return check.Entry{}, check.ErrUnknown
	}
	receipt := check.Receipt{CheckID: e.Scope.CheckID, Kind: string(e.Scope.Mode), Digest: digest}
	verified, _, err := o.store.AdvanceConnectionCheck(ctx, id, check.Verified, &receipt)
	if err == nil {
		// Only a confirmed durable terminal record releases this transient slot.
		// Failure to retire withholds a later check; it cannot erase this receipt.
		_ = o.native.RetireOriginalConnectionCheck(ctx, id, *e.Scope)
	}
	return verified, err
}

// ReceiptAvailable is a READ-ONLY original-attempt observation. Polling it never
// publishes a phase, arms an expectation, or obtains another dispatch right.
// A late proof can be reported for UNKNOWN, but cannot rewrite its history.
func (o *ConnectionCheckOwner) ReceiptAvailable(ctx context.Context, id string) bool {
	e, err := o.Observe(ctx, id)
	if err != nil || e.Scope == nil {
		return false
	}
	if e.Phase == check.Verified {
		return true
	}
	if e.Phase != check.DispatchIntent && e.Phase != check.SendAcknowledged && e.Phase != check.OutcomeUnknown {
		return false
	}
	digest, err := o.native.ConfirmOriginalConnectionCheck(ctx, id, *e.Scope)
	return err == nil && digest != "" && ctx.Err() == nil
}
