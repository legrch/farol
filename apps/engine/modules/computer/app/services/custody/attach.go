package custody

import (
	"context"
	"strconv"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// AttachCommand records the proof the connector retains.
type AttachCommand struct {
	// Wanted is the workspace the caller asked about, nil when it asked none.
	Wanted *connector.Wanted
	// Scope is what the check was asked over, nil when it has none.
	Scope *connector.AppScope
	// Admit is asked up to the write itself, or before an attachment that stands
	// is answered again; nil where nothing can withdraw it.
	Admit func() bool
}

// Evidence names the attachment that is recorded.
type Evidence struct {
	RuntimeGeneration              string
	ComputerGeneration             uint64
	WorkspaceID                    *string
	ChallengeSHA256, ReceiptSHA256 string
}

// AttachResult holds Evidence only where its status is done.
type AttachResult struct {
	Outcome
	Evidence *Evidence
}

// Attach records the answered challenge. A proof that already stands is
// answered again and nothing is written.
func (s *Service) Attach(ctx context.Context, command AttachCommand) (*AttachResult, error) {
	release, free := s.checking(false)
	if !free {
		return &AttachResult{Outcome: s.refused(ctx, codeBusy)}, nil
	}
	defer release()
	s.turn.lock()
	defer s.turn.unlock()
	outcome, evidence := s.attach(context.WithoutCancel(ctx), command)
	return &AttachResult{Outcome: outcome, Evidence: evidence}, nil
}

func (s *Service) attach(ctx context.Context, command AttachCommand) (Outcome, *Evidence) {
	current := s.deps.Records.Current(ctx)
	if current == nil {
		return s.refused(ctx, codeUnavailable), nil
	}
	record, err := settings.Held(current)
	if err != nil {
		return s.refused(ctx, codeUnavailable), nil
	}
	if command.Scope != nil && !command.Scope.Current(record) {
		return s.refused(ctx, codeChanged), nil
	}
	if held := connector.CurrentAttachment(record, s.deps.BuildID, command.Wanted); held != nil {
		if command.Admit != nil && !command.Admit() {
			return s.refused(ctx, codeChanged), nil
		}
		return s.done(ctx), &Evidence{RuntimeGeneration: held.RuntimeGeneration, ComputerGeneration: held.ComputerGeneration,
			WorkspaceID: held.WorkspaceID, ChallengeSHA256: held.ChallengeSHA256, ReceiptSHA256: held.ReceiptSHA256}
	}
	if command.Wanted != nil && !record.Computer.Selected(command.Wanted.WorkspaceID) {
		return s.refused(ctx, codeInvalid), nil
	}
	runtime, challenge := record.Connector.Runtime, record.Connector.Challenge
	if runtime == nil || runtime.State != connector.RuntimeReady || challenge == nil || !s.deps.Process.Running(ctx) {
		return s.refused(ctx, codeChallenge), nil
	}
	proof, err := s.deps.Proofs.Proof(ctx)
	switch {
	case err != nil:
		return s.refused(ctx, codeInvalid), nil
	case proof == nil:
		return s.refused(ctx, codeAbsent), nil
	case proof.ReceiptSHA256 == "" || proof.ChallengeSHA256 != challenge.ChallengeSHA256 ||
		proof.BuildID != s.deps.BuildID ||
		proof.ConnectorGeneration != strconv.FormatUint(record.Connector.Generation, 10) ||
		command.Wanted != nil && !equal(proof.WorkspaceID, command.Wanted.WorkspaceID) ||
		!record.Computer.Selected(proof.WorkspaceID):
		return s.refused(ctx, codeInvalid), nil
	}
	// The proof was read beside every other writer: the document is looked at
	// again before it is recorded.
	latest := s.deps.Records.Current(ctx)
	if latest == nil {
		return s.refused(ctx, codeChanged), nil
	}
	after, err := settings.Held(latest)
	if err != nil || after.Computer.Generation != record.Computer.Generation ||
		after.Connector.Generation != record.Connector.Generation ||
		after.Connector.Runtime == nil || after.Connector.Runtime.RuntimeGeneration != runtime.RuntimeGeneration ||
		after.Connector.Challenge == nil || after.Connector.Challenge.ChallengeSHA256 != challenge.ChallengeSHA256 ||
		!after.Computer.Selected(proof.WorkspaceID) ||
		command.Scope != nil && !command.Scope.Current(after) {
		return s.refused(ctx, codeChanged), nil
	}
	attached := s.deps.Records.Attach(ctx, connector.AttachmentProof{
		WorkspaceID: proof.WorkspaceID, RuntimeGeneration: runtime.RuntimeGeneration,
		ComputerGeneration: runtime.ComputerGeneration, BuildID: runtime.BuildID,
		ChallengeSHA256: proof.ChallengeSHA256, ReceiptSHA256: proof.ReceiptSHA256,
	}, command.Scope, s.deps.Now(), command.Admit)
	if attached.Status != Done {
		return s.passed(ctx, attached), nil
	}
	return s.done(ctx), &Evidence{RuntimeGeneration: runtime.RuntimeGeneration, ComputerGeneration: runtime.ComputerGeneration,
		WorkspaceID: proof.WorkspaceID, ChallengeSHA256: proof.ChallengeSHA256, ReceiptSHA256: proof.ReceiptSHA256}
}

func equal(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
