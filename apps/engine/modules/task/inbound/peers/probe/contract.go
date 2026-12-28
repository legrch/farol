// Package probe publishes Task's check of one Codex executable for the owner of
// the settings. It saves nothing and grants nothing.
package probe

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Request names the one file that may run: this path with these bytes.
type Request struct{ ExecutablePath, ExecutableSHA256 string }

// Control is the proof of one further control.
type Control struct{ Kind, Protocol, BaseSchemaSHA256, SchemaSHA256 string }

// Found is what the check read of the file. A control without a proof is nil.
type Found struct {
	ExecutablePath, ExecutableSHA256, Version, Protocol, SchemaSHA256 string
	Message, Interrupt                                                *Control
	// MessageLacking says that this Codex was read and lacks what a message needs.
	MessageLacking bool
}

// Refusal is the first schema proof that refused, and its closed code.
type Refusal struct{ Proof, Code string }

// Response is one check that was made. Found is nil where the baseline refused the
// file, which Refused then names.
type Response struct {
	Found   *Found
	Refused *Refusal
}

// Failure is why nothing was found out: a closed code, with no path and no output.
type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

// checker is what this contract asks of the probe service.
type checker interface {
	Check(context.Context, app.CheckQuery) (*app.CheckResult, error)
}

// Contract is the published check.
type Contract struct{ service checker }

// New publishes service. A nil one stays absent, so that Check refuses it.
func New(service checker) *Contract {
	if service == (*app.Service)(nil) {
		return &Contract{}
	}
	return &Contract{service: service}
}

// Check runs the named file, bounded by ctx. Where ctx ends first the program has
// ended when this answers.
func (c *Contract) Check(ctx context.Context, in Request) (*Response, error) {
	if c == nil || c.service == nil || ctx == nil || ctx.Err() != nil {
		return nil, &Failure{Code: codex.ProbeFailed}
	}
	result, err := c.service.Check(ctx, app.CheckQuery{Path: in.ExecutablePath,
		Expected: &codex.Expected{Path: in.ExecutablePath, SHA256: in.ExecutableSHA256}})
	if ctx.Err() != nil || err != nil || result == nil {
		return nil, &Failure{Code: codex.ProbeFailed}
	}
	if failed := result.Refused; failed != nil {
		refused := failed.Refused()
		if refused == nil {
			return nil, &Failure{Code: failed.Code}
		}
		return &Response{Refused: refusal(refused)}, nil
	}
	probed := result.Probed
	return &Response{Refused: refusal(probed.Refused()), Found: &Found{ExecutablePath: probed.Path, ExecutableSHA256: probed.SHA256,
		Version: probed.Version, Protocol: probed.Protocol, SchemaSHA256: probed.SchemaSHA256,
		Message: control(probed, codex.MessageKind, probed.Message), Interrupt: control(probed, codex.InterruptKind, probed.Interrupt),
		MessageLacking: probed.Message.Code == codex.MessageLacking}}, nil
}

func refusal(in *codex.SchemaRefusal) *Refusal {
	if in == nil {
		return nil
	}
	return &Refusal{Proof: in.Proof, Code: in.Code}
}

func control(probed codex.Probed, kind string, proof codex.Witness) *Control {
	if !proof.Supported() {
		return nil
	}
	return &Control{Kind: kind, Protocol: probed.Protocol, BaseSchemaSHA256: proof.BaseSchemaSHA256, SchemaSHA256: proof.SchemaSHA256}
}
