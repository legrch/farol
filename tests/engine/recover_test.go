//go:build darwin || linux

package engine

import (
	"os"
	"path/filepath"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/launchroot"
)

// A host says nothing of the execution fence: it asks for the recovery, and the
// engine admits a connector start over its own conclusion, also where a record
// of an earlier run stands.
func TestAConnectorStartsOnlyAfterTheEnginesOwnRecovery(t *testing.T) {
	t.Parallel()
	for name, fenced := range map[string]bool{
		"without a fence record": false,
		"over a fence record":    true,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			record := func() []string {
				found, err := filepath.Glob(filepath.Join(fx.state, "secure-mcp-connector", "computer-authority", "execution-fence", "*.json"))
				must(t, err)
				return found
			}
			if fenced {
				must(t, os.MkdirAll(filepath.Join(fx.state, "secure-mcp-connector", "computer-authority"), 0o700))
				fences, err := launchroot.Fences(fx.state)
				must(t, err)
				must(t, fences.Raise(t.Context(), clientport.RaiseParams{
					OperationID: "operation-left",
					TaskID:      "0199c0de-0000-7000-8000-00000000f101",
				}))
			}
			standIn := fx.standIn(t)
			e := fx.start(t)
			// The harness asks for the recovery with its first facts; here the
			// case does, later.
			e.recovered = true
			e.approve(fx.workspace, "read")
			e.choose(standIn)
			if got := e.starts("start", "early"); got != "refused COMPUTER_FENCE_UNHELD" {
				t.Fatal("a start before the recovery:", got)
			}
			if fenced != (len(record()) == 1) {
				t.Fatal("the records before the recovery:", record())
			}
			// Without an open registry it concludes and answers no state.
			e.call("task.context.recover", wire.Empty{}, "recover")
			e.connects("connect")
			if seen := e.connection(); !seen.Running {
				t.Fatalf("after the recovery: %+v", seen)
			}
			// A record whose summary no store owes is lowered.
			if left := record(); len(left) != 0 {
				t.Fatal("the records after the recovery:", left)
			}
			e.end(t)
		})
	}
}
