package probe

import (
	"context"
	"errors"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/proof"
	probepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
)

// Check has the picked file checked.
func (c Client) Check(ctx context.Context, pick proof.CodexPick) (*peerport.CheckResult, error) {
	asked := probepeer.Request{ExecutablePath: pick.Path}
	if pick.Expected != nil {
		asked.Expected = &probepeer.Expected{
			CanonicalPath: pick.Expected.ExecutablePath,
			SHA256:        pick.Expected.ExecutableSHA256,
		}
	}
	result, err := c.Task.Check(ctx, asked)
	if err != nil || result == nil {
		var said *probepeer.Failure
		_ = errors.As(err, &said)
		return nil, failure(said)
	}
	var refused *proof.SchemaRefusal
	if said := result.Refused; said != nil {
		refused = &proof.SchemaRefusal{
			Proof: said.Proof,
			Code:  said.Code,
		}
	}
	found := result.Found
	if found == nil {
		if refused == nil {
			return nil, failure(result.Failed)
		}
		return &peerport.CheckResult{Refused: refused}, failure(result.Failed)
	}
	return &peerport.CheckResult{
		Found: proof.Checked{
			Codex: proof.Codex{
				ExecutablePath:   found.ExecutablePath,
				ExecutableSHA256: found.ExecutableSHA256,
			},
			Version:      found.Version,
			Protocol:     found.Protocol,
			SchemaSHA256: found.SchemaSHA256,
			Capabilities: proof.Capabilities(found.Capabilities),
			Handoff:      proof.Proof(found.Handoff),
			Followup:     proof.Proof(found.Followup),
			Controls: proof.Controls{
				ExecutableSHA256: found.ExecutableSHA256,
				Message:          control(found.Message),
				Interrupt:        control(found.Interrupt),
				MessageLacking:   found.MessageLacking,
			},
		},
		Refused: refused,
	}, nil
}

// failure keeps the closed codes and tells any other failure as a failed check.
func failure(said *probepeer.Failure) error {
	if said == nil {
		return &domain.CodexFailure{Code: domain.CodexFailed}
	}
	switch code := domain.CodexCode(said.Code); code {
	case domain.CodexSelection, domain.CodexUnsafe, domain.CodexStale:
		return &domain.CodexFailure{Code: code}
	case domain.CodexIncompatible:
		return &domain.CodexFailure{
			Code:    code,
			Version: said.Version,
		}
	}
	return &domain.CodexFailure{Code: domain.CodexFailed}
}

func control(in *probepeer.Control) *proof.Control {
	if in == nil {
		return nil
	}
	return &proof.Control{
		Kind:             in.Kind,
		Protocol:         in.Protocol,
		BaseSchemaSHA256: in.BaseSchemaSHA256,
		SchemaSHA256:     in.SchemaSHA256,
	}
}
