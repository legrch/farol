package container

import (
	"context"
	"encoding/json"
	"testing"

	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/command/launch"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	"github.com/legrch/farol/apps/engine/modules/task/desktop/delegation"
	"github.com/legrch/farol/transport/desktop"
)

// NativeLaunch is the trusted launch these fixtures hand to composition.
type NativeLaunch = launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config]

// Shared wire invocation for CPU and native retirement tests. Native fixtures
// retain their Darwin build constraints and explicit native-lane admission.
func retirementCall(t *testing.T, runtime *nativeRuntime, name string, body any) *desktop.Outcome {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	method := runtime.retirementMethods()[name]
	result, err := method.Handle(context.Background(), desktop.Request{OperationID: "effect-" + name, Body: raw})
	if err != nil || result == nil {
		t.Fatal(result, err)
	}
	return result
}
