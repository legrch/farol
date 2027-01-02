//go:build unix

package startup_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	registryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/registry"
	"github.com/legrch/farol/pkg/envelope"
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
		client, desktop := container.Tunnel()
		runtime, err := container.NewNativeRuntime(context.Background(), launch, "startup-registry", boot.BuildID, client, desktop)
		if err != nil {
			t.Fatal(err)
		}
		methods, err := runtime.Methods()
		if err != nil {
			t.Fatal(err)
		}
		call := func(method, body string) *envelope.Outcome {
			t.Helper()
			out, err := methods[method].Handle(context.Background(), envelope.Request{
				OperationID: "operation",
				Body:        json.RawMessage(body),
			})
			if err != nil {
				t.Fatal(method, err)
			}
			return out
		}
		// The settings document is composed only over a state directory, and a
		// first run writes it at once. Nothing of the live tasks is made yet.
		if _, served := methods["computer.settings.document.change"]; served != named {
			t.Fatal("document route", served)
		}
		entries, err := os.ReadDir(state)
		if made := len(entries) == 1 && entries[0].Name() == "config.json"; err != nil || made != named || len(entries) > 1 {
			t.Fatal("made before open", entries, err)
		}
		opened := call("task.registry.open", `{}`)
		if named {
			if early := call("task.registry.admit", `{}`); early.Status != "refused" || early.Code != "CHATGPT_CONNECTION_NOT_VERIFIED" {
				t.Fatal("admitted before a sign-in", early.Status, early.Code)
			}
			signedIn := call("computer.settings.document.change", `{"kind":"observeChatGpt","now":"2026-12-27T10:00:00.000Z","input":"{\"preserve\":false,\"observation\":{\"state\":\"authenticated\",\"profile\":\"chatgpt.app-partition/1\",\"runtimeGeneration\":\"partition\",\"buildId\":\"`+strings.Repeat("a", 64)+`\",\"protocol\":\"chatgpt-page-readiness/1\"}}"}`)
			if signedIn.Status != "ok" || !strings.Contains(string(signedIn.Data), `"status":"done"`) {
				t.Fatal(signedIn.Status, signedIn.Code, string(signedIn.Data))
			}
			if admitted := call("task.registry.admit", `{}`); opened.Status != "ok" || admitted.Status != "ok" {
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
		// The end of the run gives the live tasks up to the next one.
		repository, err := registryrepo.New(state)
		if err != nil {
			t.Fatal(err)
		}
		if named {
			if ownResult, err := repository.OwnRegistry(context.Background()); err != nil || !ownResult.Busy {
				t.Fatal("not owned while open", ownResult, err)
			}
		}
		if err := runtime.Close(); err != nil {
			t.Fatal(err)
		}
		if named {
			ownResult, err := repository.OwnRegistry(context.Background())
			if err != nil || ownResult.Busy {
				t.Fatal("still owned after the run ended", ownResult, err)
			}
			held := ownResult.Owned
			if err := held.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
