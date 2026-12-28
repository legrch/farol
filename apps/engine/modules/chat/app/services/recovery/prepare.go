package recovery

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

// PrepareCommand selects one trusted preparation. Host publishes the captured
// handoff to the initiating host and returns the publication the host
// acknowledged; only that exact publication is ever acknowledged.
type PrepareCommand struct {
	Input domainrecovery.EmptyRecoveryInput
	Host  func(handoff.Publication) (handoff.Publication, error)
}

// PrepareResult is the durable acknowledgement of the new handoff.
type PrepareResult struct {
	Acknowledgement domainrecovery.Acknowledgement
}

// Prepare is trusted closed maintenance, never a runtime method. The
// initiating host must hold the profile's existing promotion lease and
// independently prove the failed desktop/connector/backend closed. Inspection
// cannot supply that authority. Pending remains through original child AND
// terminal-recorder close; only the qualified host may complete its existing
// desktop-marker handoff.
func (s *Service) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	if cmd.Host == nil {
		return nil, handoff.Invalid
	}
	in := cmd.Input
	var ack domainrecovery.Acknowledgement
	var preparationErr error
	preservedSuccessfully := false
	err := s.withClaims(ctx, in, func(v domainrecovery.EmptyRecoveryInspection, held *claims) (resultErr error) {
		defer func() { preparationErr = resultErr }()
		if held.preserved != nil {
			return fmt.Errorf("empty recovery preservation: %w", handoff.Refused)
		}
		preserved, err := s.deps.Archive.Preserve(ctx, in, v, store.RecoveryRechecks{Handoff: held.h.Verify, Lifecycle: held.l.Verify, Results: held.r.Verify})
		if err != nil {
			return fmt.Errorf("empty recovery preservation: %w", err)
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
		if preservedSuccessfully {
			err = errors.Join(err, handoff.Unknown)
		}
		return nil, errors.Join(err, preparationErr)
	}
	return &PrepareResult{Acknowledgement: ack}, nil
}
