package inspection

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	storeport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// RecordCommand records the trusted host's terminal facts of one original
// child after it ended. Acknowledge delivers the one reply and returns nil
// only once the host has confirmed exactly that reply; the store stays open,
// and the record incomplete, until it returns.
type RecordCommand struct {
	Profile     recovery.RecoveryProfile
	Observation capability.TerminalObservation
	Acknowledge func(storeport.RecoveryAcknowledgement) error
}

// RecordResult reports a durable terminal record whose reply the host
// confirmed.
type RecordResult struct{}

// Record never constructs a native runtime, a Chat owner, a provider or live
// admission. The running build must be the retiring publication's. The
// digests and the exit code are judged only after the handoff store opened.
// The record is published provisionally before the reply and completed only
// after the confirmation. A reply that fails or is not confirmed, or a
// confirmation that ends at or after the deadline on the service's clock, even
// when the context's own timer has not fired yet, leaves it incomplete: it is
// abandoned, which fences the store as unknown before it closes. A refused
// record is not fenced; a service without a clock refuses before any effect.
func (s *Service) Record(ctx context.Context, cmd RecordCommand) (*RecordResult, error) {
	if err := s.record(ctx, cmd); err != nil {
		return nil, err
	}
	return &RecordResult{}, nil
}

func (s *Service) record(ctx context.Context, cmd RecordCommand) (result error) {
	if s.deps.Now == nil {
		return handoff.Invalid
	}
	in := cmd.Observation
	qualified, err := s.deps.Profiles.Qualify(cmd.Profile)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, qualified.Close()) }()
	_, chat, err := qualified.Roots()
	if err != nil {
		return err
	}
	store, err := s.deps.Stores.Handoffs(ctx, cmd.Profile, chat)
	if err != nil {
		return err
	}
	recorder, err := s.deps.Recorders.Open(store)
	if err != nil {
		return errors.Join(err, store.Close())
	}
	defer func() { result = errors.Join(result, store.Close()) }()
	digest, err := handoff.Digest(in.ReceiptDigest)
	if err != nil {
		return err
	}
	ack, err := handoff.Digest(in.AckDigest)
	if err != nil {
		return err
	}
	code, err := handoff.ExitCode(in.ExitCode)
	if err != nil {
		return err
	}
	mode := handoff.GracefulStop
	if in.Forced {
		mode = handoff.ForcedStop
	}
	binding := handoff.Binding{ProfileID: cmd.Profile.ProfileID, BackendGeneration: in.BackendGeneration, BuildID: s.deps.Rules.BuildID, HostLifetimeID: in.HostLifetimeID, ChildLaunchID: in.ChildLaunchID,
		ParentRoot: journal.Root{Device: cmd.Profile.Device, Inode: cmd.Profile.Inode, OwnerUID: chat.OwnerUID}, ChatRoot: journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}}
	step, err := recorder.ObserveTerminal(ctx, handoff.Terminal{
		Publication:    handoff.Publication{Binding: binding, HandoffID: in.HandoffID, ReceiptDigest: digest},
		KnownACKDigest: ack, Kind: handoff.NormalExit, StopMode: mode,
		ExitCode: code, Signal: in.Signal,
	})
	if err != nil {
		return err
	}
	if cmd.Acknowledge == nil {
		err = handoff.Invalid
	} else {
		err = cmd.Acknowledge(storeport.RecoveryAcknowledgement{HandoffID: in.HandoffID, ReceiptDigest: in.ReceiptDigest, AckDigest: in.AckDigest})
	}
	if deadline, ok := ctx.Deadline(); ok && !s.deps.Now().Before(deadline) {
		err = errors.Join(err, context.DeadlineExceeded)
	}
	if err != nil || ctx.Err() != nil {
		return errors.Join(handoff.Unknown, err, ctx.Err(), step.Abandon(context.WithoutCancel(ctx)))
	}
	// The host confirmed in time. A failed completion is unknown and has
	// fenced the store; it is never retried.
	if _, err := step.Finalize(context.WithoutCancel(ctx)); err != nil {
		return errors.Join(handoff.Unknown, err)
	}
	return nil
}
