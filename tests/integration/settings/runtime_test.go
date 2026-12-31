//go:build unix

package settings_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/role"
)

func published(t *testing.T, runtime *role.Runtime, operation string) wire.SettingsDocumentAnswer {
	t.Helper()
	return role.Data[wire.SettingsDocumentAnswer](t, runtime.Call(t, "computer.settings.document.publish", operation, wire.Empty{}))
}

// computerFiles are the bytes of the Computer's stores, by path.
func computerFiles(t *testing.T, launch role.Launch) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(filepath.Join(launch.Profile.Root, "computer"), func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// quit ends the run as the desktop does, and records its exit.
func quit(t *testing.T, runtime *role.Runtime, launch role.Launch, handoff string) {
	t.Helper()
	if err := role.Record(context.Background(), launch, runtime.Retire(t, handoff), role.Known); err != nil {
		t.Fatal(err)
	}
}

// An established profile whose document is gone is not a first run: the runtime
// of its next start writes and publishes nothing.
func TestAnEstablishedProfileWithoutItsDocumentIsNotGivenADefault(t *testing.T) {
	launch := role.Stateful(t, role.Mutable(t, role.First(t)))
	first := role.Start(t, launch, role.Generation)
	if answer := published(t, first, "publish-established"); answer.Status != "done" || answer.State.Publication == nil {
		t.Fatalf("no approval was published: %+v", answer)
	}
	quit(t, first, launch, "handoff-1")
	saved := filepath.Join(launch.StateDirectory, "config.json")
	if err := os.Remove(saved); err != nil {
		t.Fatal(err)
	}
	before := computerFiles(t, launch)
	runtime := role.Start(t, role.Next(launch, "2"), "generation-2")
	for _, operation := range []string{"publish-lost", "publish-lost-again"} {
		answer := published(t, runtime, operation)
		if answer.Status == "done" || answer.State.Publication != nil || answer.State.Document != nil ||
			answer.State.Error == nil || *answer.State.Error != "SETTINGS_READ_FAILED" {
			t.Fatalf("served over a lost document: %+v", answer)
		}
		if _, err := os.Lstat(saved); !os.IsNotExist(err) {
			t.Fatal("a default was written", err)
		}
		for path, data := range computerFiles(t, launch) {
			if before[path] != data {
				t.Fatal("the store moved", path)
			}
		}
	}
}
