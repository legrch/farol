// Package probe has Task check the chosen Codex, in process and over its published
// contract.
package probe

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	contract "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
)

// Checker is Task's published check.
type Checker interface {
	Check(context.Context, contract.Request) (*contract.Response, error)
}

// Codex checks one Codex file.
type Codex struct{ Task Checker }

var _ peer.CodexProbe = Codex{}

// Check has the picked file checked.
func (c Codex) Check(ctx context.Context, pick settings.CodexPick) (settings.Checked, *settings.SchemaRefusal, error) {
	asked := contract.Request{ExecutablePath: pick.Path}
	if pick.Expected != nil {
		asked.Expected = &contract.Expected{CanonicalPath: pick.Expected.ExecutablePath, SHA256: pick.Expected.ExecutableSHA256}
	}
	result, err := c.Task.Check(ctx, asked)
	if err != nil || result == nil {
		var said *contract.Failure
		_ = errors.As(err, &said)
		return settings.Checked{}, nil, failure(said)
	}
	var refused *settings.SchemaRefusal
	if said := result.Refused; said != nil {
		refused = &settings.SchemaRefusal{Proof: said.Proof, Code: said.Code}
	}
	found := result.Found
	if found == nil {
		return settings.Checked{}, refused, failure(result.Failed)
	}
	return settings.Checked{Codex: settings.Codex{ExecutablePath: found.ExecutablePath, ExecutableSHA256: found.ExecutableSHA256},
		Version: found.Version, Protocol: found.Protocol, SchemaSHA256: found.SchemaSHA256,
		Capabilities: settings.Capabilities(found.Capabilities), Handoff: settings.Proof(found.Handoff), Followup: settings.Proof(found.Followup),
		Controls: settings.Controls{ExecutableSHA256: found.ExecutableSHA256, Message: control(found.Message), Interrupt: control(found.Interrupt),
			MessageLacking: found.MessageLacking}}, refused, nil
}

// failure keeps the closed codes and tells any other failure as a failed check.
func failure(said *contract.Failure) error {
	if said == nil {
		return &settings.CodexFailure{Code: settings.CodexFailed}
	}
	switch code := settings.CodexCode(said.Code); code {
	case settings.CodexSelection, settings.CodexUnsafe, settings.CodexStale:
		return &settings.CodexFailure{Code: code}
	case settings.CodexIncompatible:
		return &settings.CodexFailure{Code: code, Version: said.Version}
	}
	return &settings.CodexFailure{Code: settings.CodexFailed}
}

func control(in *contract.Control) *settings.Control {
	if in == nil {
		return nil
	}
	return &settings.Control{Kind: in.Kind, Protocol: in.Protocol, BaseSchemaSHA256: in.BaseSchemaSHA256, SchemaSHA256: in.SchemaSHA256}
}
