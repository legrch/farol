package inspection

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

// RecordCommand records the trusted host's terminal facts of one original
// child after it ended. Acknowledge delivers the one reply; the store stays
// open until it returns.
type RecordCommand struct {
	Profile     port.RecoveryProfile
	Observation port.TerminalObservation
	Acknowledge func(port.RecoveryAcknowledgement) error
}

// RecordResult reports a durable terminal record whose reply was delivered.
type RecordResult struct{}

// Record never constructs a native runtime, a Chat owner, a provider or live
// admission. The running build must be the retiring publication's. The
// digests and the exit code are judged only after the handoff store opened.
// A reply that fails, or one that ends at or after the deadline on the
// service's clock, must not leave a complete-looking publication eligible for
// another host: the store is fenced as unknown before it closes, even when the
// context's own timer has not fired yet. A refused record is not fenced; a
// service without a clock refuses before any effect.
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
	mode := port.HandoffGracefulStop
	if in.Forced {
		mode = port.HandoffForcedStop
	}
	binding := port.HandoffBinding{ProfileID: cmd.Profile.ProfileID, BackendGeneration: in.BackendGeneration, BuildID: s.deps.Rules.BuildID, HostLifetimeID: in.HostLifetimeID, ChildLaunchID: in.ChildLaunchID,
		ParentRoot: port.JournalRoot{Device: cmd.Profile.Device, Inode: cmd.Profile.Inode, OwnerUID: chat.OwnerUID}, ChatRoot: port.JournalRoot{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}}
	head, err := recorder.ObserveTerminal(ctx, port.HandoffTerminal{
		Publication:    port.HandoffPublication{Binding: binding, HandoffID: in.HandoffID, ReceiptDigest: digest},
		KnownACKDigest: ack, Kind: port.HandoffNormalExit, StopMode: mode,
		ExitCode: code, Signal: in.Signal,
	})
	if err != nil {
		return err
	}
	if cmd.Acknowledge == nil {
		err = handoff.Invalid
	} else {
		err = cmd.Acknowledge(port.RecoveryAcknowledgement{HandoffID: in.HandoffID, ReceiptDigest: in.ReceiptDigest, AckDigest: in.AckDigest})
	}
	if deadline, ok := ctx.Deadline(); ok && !s.deps.Now().Before(deadline) {
		err = errors.Join(err, context.DeadlineExceeded)
	}
	if err != nil || ctx.Err() != nil {
		return errors.Join(handoff.Unknown, err, ctx.Err(), store.Fence(context.WithoutCancel(ctx)))
	}
	// Only a reply delivered in time clears the store's pending-delivery
	// barrier. A failed clear leaves the barrier, and so the outcome, unknown.
	if err := store.Deliver(context.WithoutCancel(ctx), head); err != nil {
		return errors.Join(handoff.Unknown, err, store.Fence(context.WithoutCancel(ctx)))
	}
	return nil
}
