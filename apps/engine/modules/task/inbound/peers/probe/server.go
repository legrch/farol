// Package probe publishes Task's check of one Codex executable for the owner of
// the settings. It saves nothing and grants nothing.
package probe

import (
	"context"
	"unicode/utf8"

	probesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Expected is the file that a name has to lead to: its canonical path and the
// digest of its bytes.
type Expected struct {
	CanonicalPath string
	SHA256        string
}

// Request names one file, which may be a link. With Expected nothing but that file
// runs.
type Request struct {
	ExecutablePath string
	Expected       *Expected
}

// Proof is what one check of the schema says: digests, or the closed code of why
// there is none. Both are empty where nothing was asked.
type Proof struct {
	Code             string
	BaseSchemaSHA256 string
	SchemaSHA256     string
}

// Control is the proof of one further control.
type Control struct {
	Kind             string
	Protocol         string
	BaseSchemaSHA256 string
	SchemaSHA256     string
}

// Capabilities are what the baseline check found. It refuses a file without one of
// them.
type Capabilities struct {
	DynamicTools          bool
	CorrelatedToolCalls   bool
	DescendantObservation bool
	CollabObservation     bool
	Compaction            bool
}

// Found is what the check read of the file. A control without a proof is nil.
type Found struct {
	ExecutablePath   string
	ExecutableSHA256 string
	Version          string
	Protocol         string
	SchemaSHA256     string
	Capabilities     Capabilities
	// Handoff and Followup are the two proofs of a Task source.
	Handoff   Proof
	Followup  Proof
	Message   *Control
	Interrupt *Control
	// MessageLacking says that this Codex was read and lacks what a message needs.
	MessageLacking bool
}

// Refusal is the first schema proof that refused, and its closed code.
type Refusal struct {
	Proof string
	Code  string
}

// Response is one check that was made. Found is nil where the baseline refused the
// file: Refused then names its check and Failed is why nothing else was read.
type Response struct {
	Found   *Found
	Refused *Refusal
	Failed  *Failure
}

// Failure is why nothing was found out: a closed code, with no path and no output.
// Only an incompatible file has a Check, which refused it, and a Version, where one
// was read.
type Failure struct {
	Code    string
	Check   string
	Version string
}

func (f *Failure) Error() string { return f.Code }

// checker is what this contract asks of the probe service.
type checker interface {
	Check(context.Context, probesvc.CheckQuery) (*probesvc.CheckResult, error)
}

// Server is the published check.
type Server struct {
	service checker
}

// New publishes service. A nil one stays absent, so that Check refuses it.
func New(service checker) *Server {
	if service == (*probesvc.Service)(nil) {
		return &Server{}
	}
	return &Server{service: service}
}

// Check runs the named file, bounded by ctx. Where ctx ends first the program has
// ended when this answers.
func (c *Server) Check(ctx context.Context, in Request) (*Response, error) {
	if c == nil || c.service == nil || ctx == nil || ctx.Err() != nil {
		return nil, &Failure{Code: codex.ProbeFailed}
	}
	query := probesvc.CheckQuery{Path: in.ExecutablePath}
	if in.Expected != nil {
		query.Expected = &codex.Expected{
			Path:   in.Expected.CanonicalPath,
			SHA256: in.Expected.SHA256,
		}
	}
	result, err := c.service.Check(ctx, query)
	if ctx.Err() != nil || err != nil || result == nil {
		return nil, &Failure{Code: codex.ProbeFailed}
	}
	if failed := result.Refused; failed != nil {
		said := &Failure{
			Code:    failed.Code,
			Check:   failed.Detail,
			Version: failed.Version,
		}
		refused := codex.RefusedOf(failed)
		if refused == nil {
			return nil, said
		}
		return &Response{
			Refused: refusal(refused),
			Failed:  said,
		}, nil
	}
	probed := result.Probed
	// A path that is no text would be saved as another one.
	if !utf8.ValidString(probed.Path) {
		return nil, &Failure{Code: codex.ProbeFailed}
	}
	return &Response{
		Refused: refusal(probed.Refused()),
		Found: &Found{
			ExecutablePath:   probed.Path,
			ExecutableSHA256: probed.SHA256,
			Version:          probed.Version,
			Protocol:         probed.Protocol,
			SchemaSHA256:     probed.SchemaSHA256,
			// What the baseline check does not find, it refuses.
			Capabilities: Capabilities{
				DynamicTools:          true,
				CorrelatedToolCalls:   true,
				DescendantObservation: true,
				CollabObservation:     true,
				Compaction:            true,
			},
			Handoff:        Proof(probed.Handoff),
			Followup:       Proof(probed.Followup),
			Message:        control(probed, codex.MessageKind, probed.Message),
			Interrupt:      control(probed, codex.InterruptKind, probed.Interrupt),
			MessageLacking: probed.Message.Code == codex.MessageLacking,
		},
	}, nil
}

func refusal(in *codex.SchemaRefusal) *Refusal {
	if in == nil {
		return nil
	}
	return &Refusal{
		Proof: in.Proof,
		Code:  in.Code,
	}
}

func control(probed codex.Probed, kind string, proof codex.Witness) *Control {
	if !proof.Supported() {
		return nil
	}
	return &Control{
		Kind:             kind,
		Protocol:         probed.Protocol,
		BaseSchemaSHA256: proof.BaseSchemaSHA256,
		SchemaSHA256:     proof.SchemaSHA256,
	}
}
