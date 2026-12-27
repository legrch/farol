//go:build unix

package startup_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

const savedWorkID = "12345678-1234-4234-8234-123456789abc"
const savedWorkRecord = `{"schema":1,"operationId":"%s","kind":"readonly","phase":"result_retained","createdAt":"2026-12-26T17:00:00.000Z","updatedAt":"2026-12-26T17:01:00.000Z","result":{"state":"%s","code":null,"deltaCount":0,"observedCharacters":0,"attachmentCount":0,"totalBytes":0,"stagingCleanup":null}}`

// The outer command and backup must block even a result which can be
// retained during the installed updater's inner, already-drained check.
func TestReleaseSavedWorkUsesTheOwnersDecoders(t *testing.T) {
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
	path := filepath.Join(root, "deep-test-"+savedWorkID+".json")
	for _, status := range []string{"completed", "failed_before_submit", "not_authenticated", "outcome_unknown", "send_requested"} {
		t.Run(status, func(t *testing.T) {
			raw := fmt.Sprintf(savedWorkRecord, savedWorkID, status)
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := readers.Inspect(t.Context(), state); err == nil {
				t.Fatal("outer admission accepted retained result")
			}
			_, err := readers.InspectAfterDrain(t.Context(), state, "")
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

// Both reads are well formed and produce the same expiry. A valid change
// after the first settings read must still prevent admission.
func TestReleaseSavedWorkComparesBytesAcrossValidProjections(t *testing.T) {
	doc, err := document.Default(savedWorkID)
	if err != nil {
		t.Fatal(err)
	}
	route, err := document.Decode([]byte(`{"transport":"codex-shared-proxy/v1","socketPath":"/opt/task.sock","expectedCodexHome":"/opt/home",
	"workspaceId":"12345678-1234-4234-8234-123456789abc","projectId":"00000000-0000-4000-8000-000000000001",
	"projectRoot":"/a","projectIdentity":{"device":"1","inode":"2"},"gitCommonDirectory":"/a/.git",
	"execution":{"sandbox":"read-only","approvalPolicy":"on-request"},"harness":"codex","computerGeneration":1,
	"hostGeneration":1,"approvedAt":"2026-10-04T09:00:00.000Z","expiresAt":1791104400000}`))
	if err != nil {
		t.Fatal(err)
	}
	routed := doc.With("nativeHosts.taskRoute", route)
	for _, change := range []string{"config", "history"} {
		t.Run(change, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			state, err := os.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer state.Close()
			config := filepath.Join(root, "config.json")
			history := filepath.Join(root, "deep-test-"+savedWorkID+".json")
			write := func(path string, data []byte) {
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(config, document.File(routed))
			write(history, []byte(fmt.Sprintf(savedWorkRecord, savedWorkID, "completed")))
			readers := container.ReleaseWorkReaders()
			read := readers.Settings
			count := 0
			readers.Settings = func(raw []byte) (*int64, error) {
				expiry, err := read(raw)
				if err != nil || expiry == nil || *expiry != 1791104400000 {
					t.Fatal("invalid fixture", expiry, err)
				}
				count++
				if count == 1 {
					if change == "config" {
						write(config, document.File(routed.With("revision", 2.0)))
					} else {
						write(history, []byte(fmt.Sprintf(savedWorkRecord, savedWorkID, "not_authenticated")))
					}
				}
				return expiry, nil
			}
			if expiry, err := readers.InspectAfterDrain(t.Context(), state, fmt.Sprintf("%x", sha256.Sum256(document.File(routed)))); err == nil || expiry != nil || count != 2 {
				t.Fatal("mixed observations", expiry, err, count)
			}
		})
	}
}

// A valid backup digest alone does not bind settings to this profile.
func TestReleaseBoundSavedWork(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	state, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	reader := container.ReleaseWorkReadersFor(savedWorkID)
	// First startup can have a durable profile marker but no settings yet.
	if expiry, err := reader.Inspect(t.Context(), state); err != nil || expiry != nil {
		t.Fatal("absent initial settings", expiry, err)
	}
	if expiry, err := reader.InspectAfterDrain(t.Context(), state, ""); err != nil || expiry != nil {
		t.Fatal("absent saved settings", expiry, err)
	}
	for _, id := range []string{savedWorkID, "00000000-0000-4000-8000-000000000001"} {
		doc, err := document.Default(id)
		if err != nil {
			t.Fatal(err)
		}
		raw := document.File(doc)
		if err = os.WriteFile(filepath.Join(root, "config.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(raw))
		_, outer := reader.Inspect(t.Context(), state)
		_, inner := reader.InspectAfterDrain(t.Context(), state, digest)
		matches := id == savedWorkID
		if (outer == nil) != matches || (inner == nil) != matches {
			t.Fatal("profile mismatch", outer, inner)
		}
	}
}
