package probe

import (
	"context"
	"errors"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

func TestProbeKeepsAFailureOfTheOwner(t *testing.T) {
	failed := errors.New("private")
	got, err := New(&answering{err: failed}).Probe(context.Background(), &taskv1.CodexProbe{ExecutablePath: "/codex"})
	if got != nil || !errors.Is(err, failed) {
		t.Fatal(got, err)
	}
	checks := &answering{result: &app.CheckResult{Probed: found()}}
	got, err = New(checks).Probe(context.Background(), &taskv1.CodexProbe{ExecutablePath: "/codex"})
	if err != nil || got.Status != "completed" || got.Host.ExecutablePath != "/codex" || got.Code != nil {
		t.Fatal(got, err)
	}
}
