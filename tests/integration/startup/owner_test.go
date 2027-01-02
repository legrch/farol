//go:build unix

package startup_test

import (
	"testing"

	"github.com/legrch/farol/apps/engine/boot/container"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	handoffrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/socket"
	"github.com/legrch/farol/tests/support/role"
)

func TestOwnerCommandsUseTheHostPipeAndAreRefusedByTheSocket(t *testing.T) {
	runtime := role.Start(t, role.First(t), role.Generation)
	if got := runtime.Call(t, "computer.owner.list", "", wire.Empty{}); got.Status != "ok" || string(got.Data) != `{"commands":[],"more":false}` {
		t.Fatal("owner list", got)
	}
	if got := runtime.Call(t, "computer.owner.stop", "press", wire.ComputerOwnedCommandStop{CommandId: "absent"}); got.Status != "refused" || got.Code != "PROCESS_UNAVAILABLE" {
		t.Fatal("owner stop", got)
	}
	published, err := socket.Publish(connectorrpc.Published(), auditrpc.Published(), handoffrpc.Published())
	if err != nil {
		t.Fatal(err)
	}
	slot, err := container.SlotProcessCalls(nil, nil, nil, nil)
	if err != nil || slot["computer.process.list"].Handle == nil {
		t.Fatal("command slot", err)
	}
	for _, method := range []string{"computer.owner.list", "computer.owner.stop"} {
		if _, ok := published[method]; ok || slot[method].Handle != nil {
			t.Fatal("socket accepts owner call", method)
		}
	}
}
