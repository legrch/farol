package checkpoint

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/domain/budget"
	domaincheckpoint "github.com/legrch/farol/modules/chat/domain/checkpoint"
)

const PlanMaxItems = 128
const PlanMaxBytes = 256 << 10

// PlanMaterialization owns private copies. Each View rechecks the original
// source lease and returns detached values; edits cannot alter retained hashes.
type PlanMaterialization struct {
	owner           *Service
	items           []capability.PlanItem
	input, provider []byte
	window          budget.Window
	receipt         capability.PlanReceipt
}

// Present reports that the plan is not a typed nil.
func (m *PlanMaterialization) Present() bool { return m != nil }

func (m *PlanMaterialization) View(ctx context.Context) (capability.PlanView, error) {
	if m == nil || m.owner == nil || ctx == nil || ctx.Err() != nil {
		return capability.PlanView{}, domaincheckpoint.Invalid
	}
	if m.owner.deps.Source.Check(ctx, m.receipt.Source) != nil || ctx.Err() != nil {
		return capability.PlanView{}, budget.Stale
	}
	return capability.PlanView{Items: append([]capability.PlanItem{}, m.items...), InputJSON: append([]byte{}, m.input...), ProviderJSON: append([]byte{}, m.provider...), Window: cloneWindow(m.window), Receipt: m.receipt}, nil
}

func planIdentifier(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, c := range s {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}
func (s *Service) planMeasure(raw []byte) (budget.Metrics, error) {
	n, err := s.deps.Estimator.EstimateTokens(string(raw))
	if err != nil || n < 0 || n > budget.MaxSourceBytes {
		return budget.Metrics{}, budget.EstimateFailed
	}
	return budget.Metrics{Bytes: len(raw), CodePoints: utf8.RuneCount(raw), EstimatedTokens: n}, nil
}

// MaterializePlanQuery names one retained plan and the binding it must match.
type MaterializePlanQuery struct {
	Prepared *Prepared
	Binding  budget.Binding
}

type MaterializePlanResult struct{ Plan *PlanMaterialization }

// MaterializePlan projects the actual original materialization into the pinned
// flat no-tools input and exact stream/reasoning envelope. It does no provider
// IO, storage or consent mapping. Original instructions map to developer;
// untrusted summaries keep their user-data role. Historical calls/results are
// never removed to make a no-tools request succeed.
func (s *Service) MaterializePlan(ctx context.Context, query MaterializePlanQuery) (*MaterializePlanResult, error) {
	p, b := query.Prepared, query.Binding
	m, err := s.Materialize(ctx, MaterializeQuery{Prepared: p, Binding: b})
	if err != nil {
		return nil, err
	}
	if len(m.Body.Input) > PlanMaxItems {
		return nil, budget.RequiredTooLarge
	}
	if !planIdentifier(b.ModelID) {
		return nil, domaincheckpoint.Invalid
	}
	switch b.Effort {
	case "none", "minimal", "low", "medium", "high", "xhigh":
	default:
		return nil, domaincheckpoint.Invalid
	}
	items := make([]capability.PlanItem, 0, len(m.Body.Input))
	wireItems := make([]any, 0, len(m.Body.Input))
	for _, item := range m.Body.Input {
		v := capability.PlanItem{Kind: item.Type, Role: item.Role, CallID: item.CallID, Name: item.Name, Arguments: item.Arguments}
		switch item.Type {
		case "message":
			if len(item.Content) != 1 {
				return nil, domaincheckpoint.Invalid
			}
			v.Content = item.Content[0].Text
			if v.Role == "system" {
				v.Role = "developer"
			}
			wireItems = append(wireItems, struct {
				Type    string `json:"type"`
				Role    string `json:"role"`
				Content string `json:"content"`
			}{v.Kind, v.Role, v.Content})
		case "function_call":
			if !planIdentifier(v.CallID) || !planIdentifier(v.Name) {
				return nil, domaincheckpoint.Invalid
			}
			wireItems = append(wireItems, struct {
				Type      string `json:"type"`
				CallID    string `json:"call_id"`
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			}{v.Kind, v.CallID, v.Name, v.Arguments})
		case "function_call_output":
			if item.Output == nil || !planIdentifier(v.CallID) {
				return nil, domaincheckpoint.Invalid
			}
			v.Content = *item.Output
			wireItems = append(wireItems, struct {
				Type   string `json:"type"`
				CallID string `json:"call_id"`
				Output string `json:"output"`
			}{v.Kind, v.CallID, v.Content})
		default:
			return nil, domaincheckpoint.Invalid
		}
		items = append(items, v)
	}
	input, err := json.Marshal(items)
	if err != nil || len(input) > PlanMaxBytes {
		return nil, budget.RequiredTooLarge
	}
	provider, err := json.Marshal(struct {
		Model     string `json:"model"`
		Input     []any  `json:"input"`
		Store     bool   `json:"store"`
		Stream    bool   `json:"stream"`
		Reasoning *struct {
			Effort string `json:"effort"`
		} `json:"reasoning,omitempty"`
	}{b.ModelID, wireItems, false, true, &struct {
		Effort string `json:"effort"`
	}{b.Effort}})
	if err != nil || len(provider) > PlanMaxBytes {
		return nil, budget.RequiredTooLarge
	}
	inputUsage, err := s.planMeasure(input)
	if err != nil {
		return nil, err
	}
	usage, err := s.planMeasure(provider)
	if err != nil {
		return nil, err
	}
	if !p.policy.Fits(inputUsage) || !p.policy.Fits(usage) {
		return nil, budget.RequiredTooLarge
	}
	inputHash, err := s.deps.Digests.Digest(input)
	if err != nil || !budget.Digest(inputHash) {
		return nil, domaincheckpoint.Invalid
	}
	providerHash, err := s.deps.Digests.Digest(provider)
	if err != nil || !budget.Digest(providerHash) {
		return nil, domaincheckpoint.Invalid
	}
	tokens := max(usage.EstimatedTokens, inputUsage.EstimatedTokens)
	r := capability.PlanReceipt{CheckpointID: p.id, OperationID: p.operation, Source: m.Window.Source, Policy: p.policy, InputHash: inputHash, ProviderHash: providerHash, Usage: usage, InputUsage: inputUsage, EstimatedTokens: uint64(tokens), TokenLimit: uint64(p.policy.Limit.EstimatedTokens - p.policy.Reserve.EstimatedTokens)}
	identity, _ := json.Marshal(r)
	r.IdentityHash, err = s.deps.Digests.Digest(identity)
	if err != nil || !budget.Digest(r.IdentityHash) {
		return nil, domaincheckpoint.Invalid
	}
	if s.deps.Source.Check(ctx, r.Source) != nil || ctx.Err() != nil {
		return nil, budget.Stale
	}
	return &MaterializePlanResult{Plan: &PlanMaterialization{owner: s, items: items, input: input, provider: provider, window: cloneWindow(m.Window), receipt: r}}, nil
}

var _ capability.PlanMaterialization = (*PlanMaterialization)(nil)
