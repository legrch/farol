package settings

import (
	"bytes"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

// JSONComparator takes the JSON encoding as the canonical form of saved facts:
// decoded values are bounded and JSON compatible, and object keys are sorted.
type JSONComparator struct{}

func (JSONComparator) WorkspaceKey(workspace client.TaskCurrentWorkspace) (string, error) {
	key, err := json.Marshal(workspace)
	return string(key), err
}

func (JSONComparator) Equal(before, candidate capability.TaskSettingsProjection) (bool, error) {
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
