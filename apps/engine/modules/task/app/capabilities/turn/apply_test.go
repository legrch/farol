package turn

import (
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// A cancel carries no message and every other change a bounded one.
func TestOnlyACancelCarriesNoMessage(t *testing.T) {
	for _, c := range []struct {
		message string
		action  task.Action
		valid   bool
	}{
		{"", task.Cancel, true}, {"next", task.Cancel, false}, {"next", task.Message, true}, {"", task.Message, false},
		{strings.Repeat("a", 32769), task.Create, false},
	} {
		if validRequest(capabilityport.HandoffEffect{
			OperationID: "op",
			TaskID:      "task-1",
			Message:     c.message,
			Action:      c.action,
		}) != c.valid {
			t.Fatal(c.action, len(c.message))
		}
	}
}
