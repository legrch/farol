package settings

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
)

func (JSONComparator) WorkspaceKey(workspace source.Workspace) (string, error) {
	key, err := json.Marshal(workspace)
	return string(key), err
}
