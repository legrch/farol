//go:build unix

package startup_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/container"
)

// The outer command and backup must block even a result which can be
// retained during the installed updater's inner, already-drained check.
func TestReleaseSavedWorkUsesTheOwnersDecoders(t *testing.T) {
	const id = "12345678-1234-4234-8234-123456789abc"
	const record = `{"schema":1,"operationId":"%s","kind":"readonly","phase":"result_retained","createdAt":"2026-12-26T17:00:00.000Z","updatedAt":"2026-12-26T17:01:00.000Z","result":{"state":"%s","code":null,"deltaCount":0,"observedCharacters":0,"attachmentCount":0,"totalBytes":0,"stagingCleanup":null}}`
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	state, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	readers := container.ReleaseWorkReaders()
	path := filepath.Join(root, "deep-test-"+id+".json")
	for _, status := range []string{"completed", "failed_before_submit", "not_authenticated", "outcome_unknown", "send_requested"} {
		t.Run(status, func(t *testing.T) {
			raw := fmt.Sprintf(record, id, status)
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := readers.Inspect(t.Context(), state); err == nil {
				t.Fatal("outer admission accepted retained result")
			}
			_, err := readers.InspectAfterDrain(t.Context(), state)
			want := status == "completed" || status == "failed_before_submit" || status == "not_authenticated"
			if (err == nil) != want {
				t.Fatal("after drain", err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != raw {
				t.Fatal("history changed", err)
			}
		})
	}
}
