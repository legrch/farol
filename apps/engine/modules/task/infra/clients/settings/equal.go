package settings

import (
	"bytes"
	"encoding/json"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

func (JSONComparator) Equal(input capabilityport.EqualParams) (bool, error) {
	before, candidate := input.Before, input.Candidate

	left, err := json.Marshal(before)
	if err != nil {
		return false, err
	}
	right, err := json.Marshal(candidate)
	if err != nil {
		return false, err
	}
	return bytes.Equal(left, right), nil
}
