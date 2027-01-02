package settings

import (
	"bytes"
	"encoding/json"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

func (JSONComparator) Equal(before, candidate capabilityport.TaskSettingsProjection) (bool, error) {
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
