package custody

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ReferenceQuery asks how the tunnel client is given the saved key.
type ReferenceQuery struct{}

// ReferenceResult names the key file, never the key. Stored is false where no
// key is saved.
type ReferenceResult struct {
	Reference string
	Stored    bool
}

// Reference names the saved key and first removes the copies of one that an
// engine which died left; one that stays keeps nobody from starting. It takes no
// turn: a start asks it under the reservation which every key change holds, so no
// key is being stored beside it.
func (s *Service) Reference(context.Context, ReferenceQuery) (*ReferenceResult, error) {
	_ = s.deps.Keys.Sweep()
	stored, err := s.deps.Keys.Stored()
	if err != nil || !stored {
		return &ReferenceResult{}, err
	}
	reference, err := s.deps.Keys.Reference()
	if err != nil {
		return &ReferenceResult{}, err
	}
	return &ReferenceResult{Reference: reference, Stored: true}, nil
}

// SettleCommand records, at a launch, what the key file holds where the saved
// settings say otherwise.
type SettleCommand struct{}

// SettleResult is its answer. Stored says whether a key is saved, whatever came
// of recording it, and is nil where the key file cannot be read.
type SettleResult struct {
	Outcome
	Stored *bool
}

// Settle first removes the copies of a key that an engine which died left, which
// nobody was promised, so one that stays changes no answer. It then records
// whether a key is saved. A key file that cannot be read, and
// settings that are not shown, record nothing. It holds the gate so that no key
// change falls between the look and the record.
func (s *Service) Settle(ctx context.Context, _ SettleCommand) (*SettleResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	_ = s.deps.Keys.Sweep()
	stored, err := s.deps.Keys.Stored()
	if err != nil {
		return &SettleResult{Outcome: s.refused(ctx, codeStore)}, nil
	}
	held := s.deps.Records.Current(ctx)
	if held == nil {
		return &SettleResult{Outcome: s.refused(ctx, codeUnavailable), Stored: &stored}, nil
	}
	credential := connector.CredentialMissing
	if stored {
		credential = connector.CredentialStored
	}
	if held.Text("connectors.secureMcp.credential") == string(credential) {
		return &SettleResult{Outcome: s.done(ctx), Stored: &stored}, nil
	}
	return &SettleResult{Outcome: s.passed(ctx, s.deps.Records.SaveCredential(ctx, credential)), Stored: &stored}, nil
}
