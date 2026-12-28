package preservation

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// PreserveCommand selects one trusted preparation. Host publishes the captured
// handoff to the initiating host and returns the publication the host
// acknowledged; only that exact publication is ever acknowledged.
type PreserveCommand struct {
	Input domainrecovery.PreservedRecoveryInput
	Host  func(handoff.Publication) (handoff.Publication, error)
}

// PreserveResult is the durable acknowledgement of the new handoff.
type PreserveResult struct {
	Acknowledgement domainrecovery.Acknowledgement
}

// Preserve is separately admitted closed maintenance. The host owns exact
// process absence, its original promotion and connector fences and the
// durable initiating ACK. The old nonempty Chat is archived unchanged,
// including UNKNOWN. Only a wholly fresh empty generation is really retired
// here; no old receipt, effect outcome, host terminal or admission is inferred
// from its canonical recorded bytes.
func (s *Service) Preserve(ctx context.Context, cmd PreserveCommand) (*PreserveResult, error) {
	var boundErr error
	ctx, boundErr = Bind(ctx, s.deps.Now)
	if boundErr != nil {
		return nil, boundErr
	}
	if cmd.Host == nil {
		return nil, handoff.Invalid
	}
	in := cmd.Input
	var ack domainrecovery.Acknowledgement
	var preparationErr error
	preservedSuccessfully := false
	effectsStarted := false
	err := s.retain(ctx, in, false, func(v domainrecovery.PreservedRecoveryInspection, held *claims) (resultErr error) {
		defer func() { preparationErr = resultErr; effectsStarted = held.effectsStarted }()
		preserved, err := s.preserve(ctx, in, v, held)
		if err != nil {
			return fmt.Errorf("preserved Chat archival: %w", err)
		}
		held.preserved = preserved
		preservedSuccessfully = true
		// Every subsequent failure leaves the durable pending fence and old
		// physical archive. No partial owner or complete-looking handoff licenses
		// a new runtime, retry, deletion or restoration of the old claim.
		defer func() {
			if resultErr != nil || ctx.Err() != nil {
				resultErr = errors.Join(handoff.Unknown, resultErr, ctx.Err())
			}
		}()
		chat := preserved.NewChat
		root := domainjournal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
		journal, err := s.deps.Stores.Journal(ctx, chat)
		if err != nil {
			return err
		}
		defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
		retained, err := s.deps.Stores.Results(ctx, chat, in.Selection.Next)
		if err != nil {
			return err
		}
		defer func() { resultErr = errors.Join(resultErr, retained.Close()) }()
		origin, err := s.deps.Retirement.Retire(ctx, in.Selection.Next, s.deps.Stores.Gate(), journal)
		if err != nil {
			return err
		}
		repo, err := s.deps.Stores.Handoffs(ctx, in.Profile, chat)
		if err != nil {
			return err
		}
		defer func() { resultErr = errors.Join(resultErr, repo.Close()) }()
		owner, err := s.deps.Handoffs.Open(repo)
		if err != nil {
			return err
		}
		publication, err := owner.Capture(ctx, handoff.Binding{ProfileID: chat.ProfileID, BackendGeneration: in.Selection.Next.BackendGeneration, BuildID: s.deps.BuildID, HostLifetimeID: in.Selection.HostLifetimeID, ChildLaunchID: in.Selection.ChildLaunchID, ParentRoot: in.Selection.Current.ParentRoot, ChatRoot: root}, in.Selection.OperationID, origin)
		if err != nil {
			return err
		}
		// A missing or crossed host acknowledgement is never delivered: the new
		// store is fenced and the outcome stays unknown.
		acknowledged, err := cmd.Host(*publication)
		if err == nil && acknowledged != *publication {
			err = handoff.Unknown
		}
		if err != nil || ctx.Err() != nil {
			return errors.Join(handoff.Unknown, err, repo.Fence(context.WithoutCancel(ctx)))
		}
		head, err := owner.Acknowledge(ctx, handoff.ACK{Publication: *publication})
		if err != nil {
			return err
		}
		ack = domainrecovery.Acknowledgement{HandoffID: publication.HandoffID, ReceiptDigest: hex.EncodeToString(publication.ReceiptDigest[:]), AckDigest: hex.EncodeToString(head[:])}
		return nil
	})
	if err != nil {
		if preservedSuccessfully || effectsStarted {
			err = errors.Join(err, handoff.Unknown)
		}
		return nil, errors.Join(err, preparationErr)
	}
	return &PreserveResult{Acknowledgement: ack}, nil
}

// preserve archives the inspected nonempty Chat once, under the held claims.
// Canonical nonempty and UNKNOWN data is already qualified by those claims;
// the archive rechecks each of them and the original inventory around its
// first effect.
func (s *Service) preserve(ctx context.Context, in domainrecovery.PreservedRecoveryInput, v domainrecovery.PreservedRecoveryInspection, held *claims) (*store.RecoveryPreservation, error) {
	if held == nil || held.preserved != nil {
		return nil, handoff.Refused
	}
	return s.deps.Archive.Preserve(ctx, in, v, store.PreservedRechecks{Handoff: held.h.Verify, Lifecycle: held.l.Verify, Results: held.r.Verify, Original: held.verifyOriginal, Started: func() { held.effectsStarted = true }})
}
