package workflow

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

// JSONOutputs checks child output for JSON syntax only, never a schema.
type JSONOutputs struct{}

var _ capability.WorkflowOutputs = JSONOutputs{}

func (JSONOutputs) Document(text string) bool { return json.Valid([]byte(text)) }
