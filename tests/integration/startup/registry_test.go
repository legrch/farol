//go:build darwin

package startup_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/boot"
	"github.com/legrch/farol/transport/desktop"
)

// The live tasks of a composed runtime: nothing is made before
// task.registry.open, the files are where the desktop app keeps them, and a
// launch without a state directory refuses to open.
func TestTheLiveTasksLiveInTheLaunchStateDirectory(t *testing.T) {
	for _, named := range []bool{true, false} {
		launch := launchFixture(t, false)
		state := filepath.Join(launch.Profile.Root, "state")
		if err := os.Mkdir(state, 0o700); err != nil {
			t.Fatal(err)
		}
		if named {
			launch.StateDirectory = state
		}
		runtime, err := boot.NewNativeRuntime(context.Background(), launch, "startup-registry")
		if err != nil {
			t.Fatal(err)
		}
		methods, err := runtime.Methods()
		if err != nil {
			t.Fatal(err)
		}
		call := func(method, body string) *desktop.Outcome {
			t.Helper()
			out, err := methods[method].Handle(context.Background(), desktop.Request{OperationID: "operation", Body: json.RawMessage(body)})
			if err != nil {
				t.Fatal(method, err)
			}
			return out
		}
		if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
			t.Fatal("made before open", entries, err)
		}
		opened := call("task.registry.open", `{}`)
		if named {
			if admitted := call("task.registry.admit", `{"origin":"owner"}`); opened.Status != "ok" || admitted.Status != "ok" {
				t.Fatal(opened.Status, opened.Code, admitted.Status, admitted.Code)
			}
			for _, name := range []string{filepath.Join("live-tasks", "live-tasks.json"), "promotion.lease"} {
				if _, err := os.Lstat(filepath.Join(state, name)); err != nil {
					t.Fatal(err)
				}
			}
		} else if opened.Status != "unavailable" || opened.Code != "TASK_STATE_UNAVAILABLE" {
			t.Fatal(opened.Status, opened.Code)
		}
		if err := runtime.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
