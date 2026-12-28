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

// errNothingFound is a check that found nothing out of the file.
var errNothingFound = errors.New("CODEX_HOST_PROBE_FAILED")

// Checker is Task's published check.
type Checker interface {
	Check(context.Context, contract.Request) (*contract.Response, error)
}

// Codex checks one Codex file.
type Codex struct{ Task Checker }

var _ peer.CodexProbe = Codex{}

// Check has exactly the chosen file checked.
func (c Codex) Check(ctx context.Context, chosen settings.Codex) (settings.Checked, *settings.SchemaRefusal, error) {
	result, err := c.Task.Check(ctx, contract.Request{ExecutablePath: chosen.ExecutablePath, ExecutableSHA256: chosen.ExecutableSHA256})
	if err != nil || result == nil {
		return settings.Checked{}, nil, errNothingFound
	}
	var refused *settings.SchemaRefusal
	if said := result.Refused; said != nil {
		refused = &settings.SchemaRefusal{Proof: said.Proof, Code: said.Code}
	}
	found := result.Found
	if found == nil {
		return settings.Checked{}, refused, errNothingFound
	}
	return settings.Checked{Codex: settings.Codex{ExecutablePath: found.ExecutablePath, ExecutableSHA256: found.ExecutableSHA256},
		Version: found.Version, Protocol: found.Protocol, SchemaSHA256: found.SchemaSHA256,
		Controls: settings.Controls{ExecutableSHA256: found.ExecutableSHA256, Message: control(found.Message), Interrupt: control(found.Interrupt),
			MessageLacking: found.MessageLacking}}, refused, nil
}

func control(in *contract.Control) *settings.Control {
	if in == nil {
		return nil
	}
	return &settings.Control{Kind: in.Kind, Protocol: in.Protocol, BaseSchemaSHA256: in.BaseSchemaSHA256, SchemaSHA256: in.SchemaSHA256}
}
