package container

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/bind"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// NativeLaunch is the trusted launch these fixtures hand to composition.
type NativeLaunch = launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]

// Shared wire invocation for CPU and native retirement tests. Native fixtures
// retain their Darwin build constraints and explicit native-lane admission.
func retirementCall(t *testing.T, runtime *container, name string, body any) *envelope.Outcome {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	methods, err := invocation.Open(bind.Chat(bind.ChatServices{Retirement: runtime.chat().retirement}))
	if err != nil {
		t.Fatal(err)
	}
	method := methods[name]
	result, err := method.Handle(context.Background(), envelope.Request{OperationID: "effect-" + name, Body: raw})
	if err != nil || result == nil {
		t.Fatal(result, err)
	}
	return result
}
