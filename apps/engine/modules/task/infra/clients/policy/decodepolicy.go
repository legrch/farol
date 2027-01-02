package policy

import "github.com/legrch/farol/apps/engine/modules/task/domain/policy"

func (JSONDecoder) DecodePolicy(raw []byte) (*policy.Policy, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	v, err := decode(raw, 1<<20)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, nil
	}
	o, ok := object(v, "defaultHarness", "harnesses")
	if !ok {
		return nil, errInvalid
	}
	name, ok := o["defaultHarness"].(string)
	if !ok {
		return nil, errInvalid
	}
	harnesses, ok := o["harnesses"].(map[string]any)
	if !ok {
		return nil, errInvalid
	}
	p := &policy.Policy{
		DefaultHarness: name,
		Harnesses:      make(map[string]policy.Harness, len(harnesses)),
	}
	for name, value := range harnesses {
		h, ok := object(value, "defaultModel", "models")
		if !ok {
			return nil, errInvalid
		}
		def, ok := h["defaultModel"].(string)
		if !ok {
			return nil, errInvalid
		}
		models, ok := h["models"].(map[string]any)
		if !ok {
			return nil, errInvalid
		}
		harness := policy.Harness{
			DefaultModel: def,
			Models:       make(map[string]policy.Model, len(models)),
		}
		for alias, value := range models {
			m, ok := object(value, "model", "defaultEffort")
			if !ok {
				return nil, errInvalid
			}
			model, ok := m["model"].(string)
			if !ok {
				return nil, errInvalid
			}
			effort, ok := optionalString(m, "defaultEffort")
			if !ok {
				return nil, errInvalid
			}
			harness.Models[alias] = policy.Model{
				Model:         model,
				DefaultEffort: effort,
			}
		}
		p.Harnesses[name] = harness
	}
	return p, nil
}
