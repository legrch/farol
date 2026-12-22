package container

import (
	"context"
	"encoding/json"
	"testing"

	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	launchcommand "github.com/legrch/farol/modules/computer/command/launch"
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/desktop"
)

// NativeLaunch is the trusted launch these fixtures hand to composition.
type NativeLaunch = launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config]

// handoffRoots is the handoff roots of a launch, as composition derives them.
func handoffRoots(launch NativeLaunch, chat profile.Root) handoffrepo.Roots {
	return handoffrepo.RootsOf(launch.Profile, chat, chathandoff.RecordValidator{})
}

// Shared wire invocation for CPU and native retirement tests. Native fixtures
// retain their Darwin build constraints and explicit native-lane admission.
func retirementCall(t *testing.T, runtime *NativeRuntime, name string, body any) *desktop.Outcome {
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
