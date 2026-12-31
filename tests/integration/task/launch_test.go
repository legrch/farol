package task_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	"github.com/legrch/farol/tests/support/role"
)

func TestNativeCodexReadTrustedSelectionAndNilRemainInert(t *testing.T) {
	for _, in := range []tasklaunch.Read{
		{HostID: "other", TrustedTemp: "/app/tmp"}, {HostID: "codex", TrustedTemp: "relative"},
		{HostID: "codex", TrustedTemp: "/app/../tmp"}, {HostID: "codex", TrustedTemp: "/"},
	} {
		if in.Valid() {
			t.Fatal("crossed launcher selection accepted", in)
		}
		// This validation runs before ANY native runtime construction.
		client, desktop := container.Tunnel()
		if r, err := container.NewNativeRuntime(context.Background(), role.Launch{CodexRead: &in}, "generation", boot.BuildID, client, desktop); r != nil || err == nil {
			t.Fatal("invalid selection reached native startup")
		}
	}
	if !(tasklaunch.Read{HostID: "codex", TrustedTemp: "/app/tmp"}).Valid() {
		t.Fatal("explicit codex slot rejected")
	}
	client, desktop := container.Tunnel()
	r, err := container.NewNativeRuntime(context.Background(), role.First(t), role.Generation, boot.BuildID, client, desktop)
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.ReadSelectedCodex(context.Background(), thread.Request{})
	nativeReadCode(t, out, err, "TASK_UNAVAILABLE")
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}
