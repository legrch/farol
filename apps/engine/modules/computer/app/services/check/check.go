package check

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorcheck "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
)

// Existing Access Store owns durable attempts. This pure app service selects the
// original scope and sequences ONLY short Go calls. It has no browser or
// filesystem implementation and cannot Send while an owner lock is held.
type Store interface {
	ClaimConnectionCheck(context.Context, check.Request) (check.Entry, bool, error)
	PrepareConnectionCheck(context.Context, string, connectorcheck.Scope) (check.Entry, string, error)
	AdvanceConnectionCheck(context.Context, string, check.Phase, *check.Receipt) (check.Entry, bool, error)
	CheckStatus(context.Context, string) (check.Entry, bool, error)
}

type Scope struct {
	ProfileID, OwnerID, ComputerID string
}

// Dependencies are the complete inputs for one connection check owner.
type Dependencies struct {
	Store     Store
	Native    capability.ConnectionCheckNative
	Digester  client.ConnectionCheckDigester
	Scope     Scope
	Slot      capability.CheckSlot
	Timers    client.Timers
	Readiness Readiness
}

type Owner struct {
	store       Store
	native      capability.ConnectionCheckNative
	digester    client.ConnectionCheckDigester
	scope       Scope
	holds       *checkHolds
	readiness   Readiness
	checked     checkedOver
	settlements *settlements
}

var errIncomplete = errors.New("incomplete connection check dependencies")

// New binds the slot and the settings before the first check can be claimed.
func New(d Dependencies) (*Owner, error) {
	r := d.Readiness
	if d.Slot == nil || d.Timers == nil {
		return nil, check.ErrBusy
	}
	if d.Store == nil || d.Native == nil || d.Digester == nil ||
		d.Scope.ProfileID == "" || d.Scope.OwnerID == "" || d.Scope.ComputerID == "" ||
		r.Records == nil || r.Process == nil || r.Claims == nil || r.Recovered == nil ||
		r.Attachments == nil || r.BuildID == "" {
		return nil, errIncomplete
	}
	o := &Owner{store: d.Store, native: d.Native, digester: d.Digester, scope: d.Scope, readiness: r,
		checked: checkedOver{turn: make(chan struct{}, 1)}, settlements: newSettlements()}
	o.holds = &checkHolds{slot: d.Slot, timers: d.Timers, turn: make(chan struct{}, 1), settle: o.settle}
	return o, nil
}

// Disabled refuses every operation for a role that serves no connection checks.
func Disabled() *Owner { return &Owner{} }

func (o *Owner) valid() bool {
	return o != nil && o.holds != nil
}

func (o *Owner) Claim(ctx context.Context, id, fingerprint string) (check.Entry, bool, error) {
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
		if _, standing := o.holds.keep(id, claimed); !standing {
			// A Stop came while the claim was written: nothing holds this
			// attempt for a later Stop to end, so it ends here.
			o.settle(id)
			return check.Entry{}, false, check.ErrRefused
		}
	default:
		o.holds.ask(id)
	}
	return e, first, err
}

// Observation is one attempt as the engine holds it now.
type Observation struct {
	Entry check.Entry
	// Settling says that the engine has not ended the armed check yet.
	Settling bool
	// Attachment is what became of the record of a verified attachment, for the
	// attempt that this engine ended last.
	Attachment check.AttachmentRecord
}

func (o *Owner) Observe(ctx context.Context, id string) (Observation, error) {
	if !o.valid() || ctx == nil || ctx.Err() != nil {
		return Observation{}, check.ErrRefused
	}
	// The settlement is read before the entry: it publishes its phase before it
	// says that it ended, so a check it verified is never told as ended without.
	// Where somebody else ended the check, that phase may still be on its way.
	settling, attachment := o.settlements.state(id)
	e, err := o.entry(ctx, id)
	if err != nil {
		return Observation{}, err
	}
	o.holds.ask(id)
	return Observation{Entry: e, Settling: settling, Attachment: attachment}, nil
}

// entry reads the durable attempt id.
func (o *Owner) entry(ctx context.Context, id string) (check.Entry, error) {
	e, ok, err := o.store.CheckStatus(ctx, id)
	if err != nil {
		return check.Entry{}, err
	}
	if !ok {
		return check.Entry{}, check.ErrRefused
	}
	return e, nil
}

// Prepare is called only after the browser document/draft/selection preflight.
// It does not arm or dispatch anything. The exact prompt and fresh status check
// nonce are produced by Go, stored with their digest and returned unchanged.
func (o *Owner) Prepare(ctx context.Context, id string, selected client.ConnectionCheckSelection) (check.Entry, string, error) {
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
	existing, err := o.entry(ctx, id)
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
	held, err := o.readiness.settings(ctx)
	if err != nil {
		return check.Entry{}, "", check.ErrRefused
	}
	selected.WorkspaceID = folderOf(held)
	switch selected.Mode {
	case connectorcheck.Status:
		if !current.ProofCurrent || current.ProofDigest == "" ||
			(selected.AttachmentDigest != "" && selected.AttachmentDigest != current.ProofDigest) ||
			selected.Challenge != "" ||
			selected.WorkspaceID != current.ProofWorkspaceID {
			return check.Entry{}, "", check.ErrRefused
		}
		// Never take the current Go proof digest from Settings or renderer.
		// The exact original native verifier is the source of this field.
		selected.AttachmentDigest = current.ProofDigest
	case connectorcheck.Bootstrap:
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
	prepared, prompt, err := o.store.PrepareConnectionCheck(ctx, id, connectorcheck.Scope{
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
		if _, standing := o.holds.keep(id, claimed); !standing {
			return check.Entry{}, "", check.ErrRefused
		}
		kept = true
		o.freeze(id, held, selected, current)
	}
	return prepared, prompt, err
}

// Arm publishes the one original dispatch intent BEFORE permitting browser
// activation. Go owns the active checkId and arms only the matching live slot.
// An arm that fails after the intent gave no permit, so nothing was sent: the
// attempt is settled at once, never dispatched again. An armed check is ended
// by its settlement, whether anybody asks about it or not.
func (o *Owner) Arm(ctx context.Context, id string) (check.Entry, error) {
	if o == nil || ctx == nil {
		return check.Entry{}, check.ErrRefused
	}
	if !o.valid() {
		return check.Entry{}, check.ErrBusy
	}
	release, err := o.holds.enter(id)
	if err != nil {
		return check.Entry{}, err
	}
	defer release()
	started, intended := false, false
	pending, open := o.settlements.admit(id)
	if !open {
		o.holds.fail(id, armed)
		return check.Entry{}, check.ErrRefused
	}
	// Close waits for this arm too, and so for what it records.
	defer func() {
		if started {
			return
		}
		// Whoever ends the hold settles the attempt. Once this arm has let go of
		// it nobody else can, so an attempt is not settled twice.
		o.holds.fail(id, armed)
		if intended && !o.holds.ended(id) {
			o.settle(id)
		}
		o.settlements.finish(pending, "")
	}()
	if ctx.Err() != nil {
		return check.Entry{}, check.ErrRefused
	}
	e, first, err := o.store.AdvanceConnectionCheck(ctx, id, check.DispatchIntent, nil)
	if err != nil || !first {
		return check.Entry{}, check.ErrUnknown
	}
	intended = true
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
	// Ended while it was armed: the desktop sends nothing for such a check.
	ended, standing := o.holds.keep(id, armed)
	if !standing {
		return check.Entry{}, check.ErrUnknown
	}
	if !o.settlements.start(pending) {
		o.holds.end(id)
		return check.Entry{}, check.ErrUnknown
	}
	started = true
	o.await(pending, *e.Scope, ended)
	return e, nil
}

// RecordSend records a known Send. No slot refuses it: the record is of what
// already happened. The hold stays the settlement's, save where the Send cannot
// count for its check.
func (o *Owner) RecordSend(ctx context.Context, id string) (check.Entry, error) {
	if !o.valid() || ctx == nil || ctx.Err() != nil {
		return check.Entry{}, check.ErrRefused
	}
	e, _, err := o.store.AdvanceConnectionCheck(ctx, id, check.SendAcknowledged, nil)
	if err != nil && o.holds.ended(id) {
		return check.Entry{}, check.ErrUnknown
	}
	if err != nil || e.Scope == nil {
		return e, err
	}
	// Only a durably recorded Send lets an argument-free status call count for
	// this check. If the slot cannot record it (closing, restarted, re-armed or
	// a cancelled call), no call can acknowledge this check any more: end it
	// unknown now, with a classified reason, rather than leave it to time out.
	// It is never re-sent and never verified. A failed settle leaves the
	// recorded Send, which the next owner check settles as unknown.
	if err = o.native.RecordOriginalStatusSend(ctx, id, *e.Scope); err != nil {
		kept := context.WithoutCancel(ctx)
		if _, _, err = o.store.AdvanceConnectionCheck(kept, id, check.OutcomeUnknown, nil); err != nil {
			// A receipt may have verified the attempt meanwhile, which retired the
			// slot's check: the Send counted, and the settlement keeps the hold
			// while it records.
			if now, readErr := o.entry(kept, id); readErr == nil && now.Phase == check.Verified {
				return now, nil
			}
		}
		o.holds.end(id)
		return check.Entry{}, errors.Join(check.ErrUnknown, check.ErrSendUnrecorded)
	}
	o.holds.ask(id)
	return e, nil
}
func (o *Owner) RefuseBeforeDispatch(ctx context.Context, id string) (check.Entry, error) {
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
