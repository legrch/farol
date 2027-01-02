package policy

import "github.com/legrch/farol/apps/engine/modules/task/domain/policy"

func (JSONDecoder) DecodeSelection(raw []byte) (policy.Request, error) {
	v, err := decode(raw, 4096)
	if err != nil {
		return policy.Request{}, err
	}
	o, ok := object(v, "harness", "model", "effort")
	if !ok {
		return policy.Request{}, errInvalid
	}
	harness, hOK := optionalString(o, "harness")
	model, mOK := optionalString(o, "model")
	effort, eOK := optionalString(o, "effort")
	if !hOK || !mOK || !eOK {
		return policy.Request{}, errInvalid
	}
	return policy.Request{
		Harness: harness,
		Model:   model,
		Effort:  effort,
	}, nil
}
