package task_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	launchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	"github.com/legrch/farol/tests/support/role"
)

func TestNativeCodexReadTrustedSelectionAndNilRemainInert(t *testing.T) {
	for _, in := range []launchcli.Read{
		{HostID: "other", TrustedTemp: "/app/tmp"}, {HostID: "codex", TrustedTemp: "relative"},
		{HostID: "codex", TrustedTemp: "/app/../tmp"}, {HostID: "codex", TrustedTemp: "/"},
	} {
		if in.Valid() {
			t.Fatal("crossed launcher selection accepted", in)
		}
		// This validation runs before ANY native runtime construction.
		client, desktop := container.Tunnel()
		launch := role.First(t)
		launch.CodexRead = &in
		if r, err := container.NewNativeRuntime(context.Background(), launch, role.Generation, boot.BuildID, client, desktop); r != nil || err == nil {
			t.Fatal("invalid selection reached native startup")
		}
	}
	if !(launchcli.Read{
		HostID:      "codex",
		TrustedTemp: "/app/tmp",
	}).Valid() {
		t.Fatal("explicit codex slot rejected")
	}
	client, desktop := container.Tunnel()
	r, err := container.NewNativeRuntime(context.Background(), role.First(t), role.Generation, boot.BuildID, client, desktop)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}
