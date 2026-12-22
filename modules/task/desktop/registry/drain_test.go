package registry

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestDrainAnswersWhatIsStillRunning(t *testing.T) {
	h := opened(t)
	var drained wire.TaskRegistryDrained
	h.ok("task.registry.drain", `{}`, "TaskRegistryDrained", &drained)
	if drained.Revision != "0" || drained.Running == nil || len(drained.Running) != 0 {
		t.Fatalf("%+v", drained)
	}
}
