package registry

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestDrainAnswersTheRevision(t *testing.T) {
	h := opened(t)
	var drained wire.TaskRegistryDrained
	h.ok("task.registry.drain", `{}`, "TaskRegistryDrained", &drained)
	if drained.Revision != "0" {
		t.Fatalf("%+v", drained)
	}
}
