package inspection

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// RecordTerminalCommand records the trusted host's terminal facts of one original
// child after it ended. The host confirms the one reply
// while the store is open and the record is still incomplete.
type RecordTerminalCommand struct {
	Profile     recovery.RecoveryProfile
	Observation recovery.TerminalObservation
}

// RecordTerminalResult reports a durable terminal record whose reply the host
// confirmed.
type RecordTerminalResult struct{}

// RecordTerminal never constructs a native runtime, a Chat owner, a provider or live
// admission. The running build must be the retiring publication's. The
// digests and the exit code are judged only after the handoff store opened.
// The record is published provisionally before the reply and completed only
// after the confirmation. A reply that fails or is not confirmed, or a
// confirmation that ends at or after the deadline on the service's clock, even
// when the context's own timer has not fired yet, leaves it incomplete: it is
// abandoned, which fences the store as unknown before it closes. A refused
// record is not fenced; a service without a clock refuses before any effect.
func (s Recorder) RecordTerminal(ctx context.Context, cmd RecordTerminalCommand) (*RecordTerminalResult, error) {
	if err := s.record(ctx, cmd); err != nil {
		return nil, err
	}
	return &RecordTerminalResult{}, nil
}

// Recorder binds the reply to one terminal observation.
type Recorder struct {
	service     *Service
	acknowledge func(recovery.Acknowledgement) error
}

func For(s *Service, acknowledge func(recovery.Acknowledgement) error) Recorder {
	return Recorder{s, acknowledge}
}

func (s Recorder) record(ctx context.Context, cmd RecordTerminalCommand) (result error) {
	if s.service.deps.Now == nil {
		return domain.ErrHandoffInvalid
	}
	in := cmd.Observation
	qualified, err := s.service.deps.Profiles.Qualify(cmd.Profile)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, qualified.Close()) }()
	_, chat, err := qualified.Roots()
	if err != nil {
		return err
	}
	store, err := s.service.deps.Stores.Handoffs(ctx, repoport.HandoffsParams{
		Profile: cmd.Profile,
		Chat:    chat,
	})
	if err != nil {
		return err
	}
	recorder, err := s.service.deps.Recorders.Open(store)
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
	binding := handoff.Binding{
		ProfileID:         cmd.Profile.ProfileID,
		BackendGeneration: in.BackendGeneration,
		BuildID:           s.service.deps.BuildID,
		HostLifetimeID:    in.HostLifetimeID,
		ChildLaunchID:     in.ChildLaunchID,
		ParentRoot: journal.Root{
			Device:   cmd.Profile.Device,
			Inode:    cmd.Profile.Inode,
			OwnerUID: chat.OwnerUID,
		},
		ChatRoot: journal.Root{
			Device:   chat.Device,
			Inode:    chat.Inode,
			OwnerUID: chat.OwnerUID,
		},
	}
	return recorder.ObserveTerminal(ctx, handoff.Terminal{
		Publication: handoff.Publication{
			Binding:       binding,
			HandoffID:     in.HandoffID,
			ReceiptDigest: digest,
		},
		KnownACKDigest: ack,
		Kind:           handoff.NormalExit,
		StopMode:       mode,
		ExitCode:       code,
		Signal:         in.Signal,
	}, func(ctx context.Context) error {
		var err error
		if s.acknowledge == nil {
			err = domain.ErrHandoffInvalid
		} else {
			err = s.acknowledge(recovery.Acknowledgement{
				HandoffID:     in.HandoffID,
				ReceiptDigest: in.ReceiptDigest,
				AckDigest:     in.AckDigest,
			})
		}
		if deadline, ok := ctx.Deadline(); ok && !s.service.deps.Now().Before(deadline) {
			err = errors.Join(err, context.DeadlineExceeded)
		}
		return err
	})
}
