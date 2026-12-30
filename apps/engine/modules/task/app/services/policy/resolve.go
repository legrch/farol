package policy

import (
	"context"
	"strings"

	kerneldigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

// ResolveQuery is one configured-policy snapshot and one raw selection.
type ResolveQuery struct{ Config, Selection []byte }

// ResolveResult carries every outcome in Status; Resolve itself never errors.
type ResolveResult struct {
	Status       Status
	Selection    *Selection
	ConfigSHA256 string
}

// Resolve uses one snapshot and preserves the TypeScript resolver's refusal
// ordering. Raw wire limits include whitespace and are intentionally narrower
// than an already-parsed JavaScript value. Inputs must not be mutated during
// this call; outputs retain no mutable input or decoder-owned pointers.
func (s *Service) Resolve(_ context.Context, query ResolveQuery) (*ResolveResult, error) {
	configJSON, requestJSON := query.Config, query.Selection
	if s == nil || s.decoder == nil {
		return &ResolveResult{Status: Unavailable}, nil
	}
	if len(configJSON) > MaxPolicyBytes {
		return &ResolveResult{Status: ConfigInvalid}, nil
	}
	p, err := s.decoder.DecodePolicy(append([]byte(nil), configJSON...))
	if err != nil {
		return &ResolveResult{Status: ConfigInvalid}, nil
	}
	if p == nil {
		return &ResolveResult{Status: ConfigMissing}, nil
	}
	if !validPolicy(*p) {
		return &ResolveResult{Status: ConfigInvalid}, nil
	}
	if len(requestJSON) > MaxSelectionBytes {
		return &ResolveResult{Status: SelectionInvalid}, nil
	}
	r, err := s.decoder.DecodeSelection(append([]byte(nil), requestJSON...))
	if err != nil || !optional(r.Harness, taskName) || !optional(r.Model, taskName) || !optional(r.Effort, effortName) {
		return &ResolveResult{Status: SelectionInvalid}, nil
	}
	harness := fallback(r.Harness, p.DefaultHarness)
	h, ok := p.Harnesses[harness]
	if !ok {
		return &ResolveResult{Status: HarnessMissing}, nil
	}
	supported := false
	for _, name := range s.supported {
		supported = supported || name == harness
	}
	if !supported {
		return &ResolveResult{Status: HarnessUnsupported}, nil
	}
	alias := fallback(r.Model, h.DefaultModel)
	m, ok := h.Models[alias]
	if !ok {
		return &ResolveResult{Status: ModelMissing}, nil
	}
	if s.digester == nil {
		return &ResolveResult{Status: Unavailable}, nil
	}
	digest, err := s.digester.Digest(*p)
	if err != nil || !kerneldigest.Valid(digest) {
		return &ResolveResult{Status: Unavailable}, nil
	}
	effort := r.Effort
	if effort == nil {
		effort = m.DefaultEffort
	}
	selection := &Selection{Harness: strings.Clone(harness), ModelAlias: strings.Clone(alias), Model: strings.Clone(m.Model)}
	if effort != nil {
		value := strings.Clone(*effort)
		selection.Effort = &value
	}
	return &ResolveResult{Status: Ready, Selection: selection, ConfigSHA256: strings.Clone(digest)}, nil
}

func fallback(v *string, otherwise string) string {
	if v != nil {
		return *v
	}
	return otherwise
}
