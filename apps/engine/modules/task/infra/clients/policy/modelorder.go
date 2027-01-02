package policy

import (
	"bytes"
	"encoding/json"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

// ModelOrder reads the source object after FindPolicy has checked all shapes,
// duplicate keys and Unicode. The application owns full semantic validation.
func (decoder JSONDecoder) ModelOrder(input clientport.ModelOrderParams) ([]string, error) {
	raw, harness := input.ConfigJSON, input.Harness

	policy, err := decoder.FindPolicy(raw)
	if err != nil || policy == nil {
		return nil, errInvalid
	}
	if _, ok := policy.Harnesses[harness]; !ok {
		return nil, errInvalid
	}
	var wire struct {
		Harnesses map[string]struct {
			Models json.RawMessage
		}
	}
	if json.Unmarshal(raw, &wire) != nil {
		return nil, errInvalid
	}
	d := json.NewDecoder(bytes.NewReader(wire.Harnesses[harness].Models))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, errInvalid
	}
	order := make([]string, 0, len(policy.Harnesses[harness].Models))
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return nil, errInvalid
		}
		key, ok := token.(string)
		if !ok {
			return nil, errInvalid
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, errInvalid
		}
		order = append(order, key)
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') {
		return nil, errInvalid
	}
	return order, nil
}
