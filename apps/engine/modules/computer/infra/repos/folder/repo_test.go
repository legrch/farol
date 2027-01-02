//go:build darwin || linux

package folder

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

const (
	editID      = "00000000-0000-4000-8000-0000000000ee"
	workspaceID = "00000000-0000-4000-8000-000000000001"
)

var admitted = delivery.Pending{
	OperationID:        editID,
	WorkspaceID:        workspaceID,
	ComputerGeneration: 3,
	RelativePath:       "notes/a.txt",
}

// written is one record as the desktop wrote it, in the order it wrote it.
func written(phase, outcome string) string {
	return `{"schemaVersion":1,"kind":"workspace_mutation","record":{"identity":{"operationId":"` + editID +
		`","ownerId":"owner-desktop","sessionId":"desktop-computer-session","taskId":"desktop-computer-task","taskEpoch":3,` +
		`"participantId":"desktop-main"},"workspaceId":"` + workspaceID + `","requestDigest":"` + strings.Repeat("f", 64) +
		`","phase":"` + phase + `","outcome":` + outcome + "}}\n"
}

var receiptJSON = `{"receipt":{"kind":"workspace.mutation","operation":"edit","relativePath":"notes/a.txt","bytes":12,` +
	`"replacements":1,"beforeSha256":null,"afterSha256":"` + strings.Repeat("9", 64) + `"}}`

// journal is an empty journal and the file the record of the edit would be.
func journal(t *testing.T) (Repo, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{root, filepath.Join(root, "mutations")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sum := sha256.Sum256([]byte(`["` + editID + `","owner-desktop","desktop-computer-session","desktop-computer-task",3,"desktop-main"]`))
	return Repo{Root: root}, filepath.Join(root, "mutations", hex.EncodeToString(sum[:])+".json")
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestARecordIsReadAndAnAbsentOneWasNeverAdmitted(t *testing.T) {
	ctx := context.Background()
	j, path := journal(t)
	for label, missing := range map[string]Repo{
		"no record":  j,
		"no journal": {Root: j.Root + "/absent"},
	} {
		if found, err := missing.Read(ctx, admitted); found != nil || err != nil {
			t.Fatal(label, found, err)
		}
	}
	write(t, path, written("completed", receiptJSON))
	found, err := j.Read(ctx, admitted)
	if err != nil || found.Phase != "completed" || found.Written.RelativePath != "notes/a.txt" || found.Written.Bytes != 12 ||
		found.Written.BeforeSHA256 != nil {
		t.Fatal(found, err)
	}
	write(t, path, written("failed", `{"code":"WORKSPACE_EDIT_NO_MATCH","source":"native-workspace"}`))
	if found, err = j.Read(ctx, admitted); err != nil || found.Phase != "failed" || found.Failure != "WORKSPACE_EDIT_NO_MATCH" {
		t.Fatal(found, err)
	}
	for _, phase := range []string{"prepared", "outcome_unknown"} {
		outcome := "null"
		if phase == "outcome_unknown" {
			outcome = `{"code":"WORKSPACE_MUTATION_OUTCOME_UNKNOWN","source":"operation-store"}`
		}
		write(t, path, written(phase, outcome))
		if found, err = j.Read(ctx, admitted); err != nil || found.Phase != phase {
			t.Fatal(phase, found, err)
		}
	}
}

// storedRefusals are the codes a failed record may hold, as recorded for the
// window. The test of the codes keeps the record complete.
func storedRefusals(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/stored-edit-refusals.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded map[string]string
	if err := json.Unmarshal(raw, &recorded); err != nil {
		t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(recorded))
}

// After a restart a refused edit is observed from its record, whatever code it
// holds. The three codes of the authority store are never written in this form.
func TestEveryStoredRefusalIsReadFromTheRecord(t *testing.T) {
	storeOnly := []string{"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "COMPUTER_PARTICIPANT_NOT_FOUND", "COMPUTER_APPROVAL_NOT_FOUND"}
	for _, code := range storedRefusals(t) {
		if slices.Contains(storeOnly, code) {
			continue
		}
		j, path := journal(t)
		write(t, path, written("failed", `{"code":"`+code+`","source":"native-workspace"}`))
		if found, err := j.Read(context.Background(), admitted); err != nil || found.Phase != "failed" || found.Failure != code {
			t.Error(code, found, err)
		}
	}
}

func TestWhatCannotBeReadSafelyIsNotAnAnswer(t *testing.T) {
	good := written("completed", receiptJSON)
	for name, spoil := range map[string]func(t *testing.T, j *Repo, path string){
		"a record of another user": func(_ *testing.T, j *Repo, _ string) { j.user = func() int { return os.Geteuid() + 1 } },
		"a record others can read": func(t *testing.T, _ *Repo, path string) {
			if err := os.Chmod(path, 0o604); err != nil {
				t.Fatal(err)
			}
		},
		"a pipe": func(t *testing.T, _ *Repo, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := unix.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"a link": func(t *testing.T, _ *Repo, path string) {
			kept := filepath.Join(filepath.Dir(filepath.Dir(path)), "kept")
			if err := os.Rename(path, kept); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(kept, path); err != nil {
				t.Fatal(err)
			}
		},
		"a second name": func(t *testing.T, _ *Repo, path string) {
			if err := os.Link(path, filepath.Join(filepath.Dir(path), "other")); err != nil {
				t.Fatal(err)
			}
		},
		"a journal others can read": func(t *testing.T, _ *Repo, path string) {
			if err := os.Chmod(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"a write left behind": func(t *testing.T, _ *Repo, path string) {
			write(t, filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".tmp-uncertain"), "preserve")
		},
		"a record of another folder": func(t *testing.T, _ *Repo, path string) {
			write(t, path, strings.Replace(good, workspaceID, "00000000-0000-4000-8000-000000000003", 1))
		},
		"a member spelled otherwise": func(t *testing.T, _ *Repo, path string) {
			write(t, path, strings.Replace(good, `"phase"`, `"Phase"`, 1))
		},
		"more after the record": func(t *testing.T, _ *Repo, path string) { write(t, path, good+"{}") },
		"a receipt of another file": func(t *testing.T, _ *Repo, path string) {
			write(t, path, strings.Replace(good, "notes/a.txt", "notes/b.txt", 1))
		},
		"a half count": func(t *testing.T, _ *Repo, path string) {
			write(t, path, strings.Replace(good, `"bytes":12`, `"bytes":12.5`, 1))
		},
		"another participant": func(t *testing.T, _ *Repo, path string) {
			write(t, path, strings.Replace(good, "desktop-main", "desktop-other", 1))
		},
		"a journal too large to look through": func(t *testing.T, _ *Repo, path string) {
			for i := range journalEntries {
				write(t, filepath.Join(filepath.Dir(path), "other-"+hex.EncodeToString([]byte{byte(i >> 8), byte(i)})), "")
			}
		},
	} {
		j, path := journal(t)
		write(t, path, good)
		spoil(t, &j, path)
		if found, err := j.Read(context.Background(), admitted); err == nil {
			t.Error(name, found)
		}
	}
}

func TestOnlyAnIdentifiedEditIsLookedFor(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	j, path := journal(t)
	write(t, path, written("completed", receiptJSON))
	for name, ask := range map[string]func() (*capabilityport.FolderRecorded, error){
		"an ended request": func() (*capabilityport.FolderRecorded, error) { return j.Read(ended, admitted) },
		"no root":          func() (*capabilityport.FolderRecorded, error) { return Repo{}.Read(context.Background(), admitted) },
		"a name that is no identifier": func() (*capabilityport.FolderRecorded, error) {
			return j.Read(context.Background(), delivery.Pending{
				OperationID:        `x","`,
				ComputerGeneration: 3,
			})
		},
		"no generation": func() (*capabilityport.FolderRecorded, error) {
			return j.Read(context.Background(), delivery.Pending{
				OperationID: editID,
				WorkspaceID: workspaceID,
			})
		},
	} {
		if found, err := ask(); err == nil {
			t.Error(name, found)
		}
	}
}

func TestNewNamesTheWorkspaceMutationsFolder(t *testing.T) {
	if got, want := New("/state").Root, filepath.Join("/state", "workspace-mutations"); got != want {
		t.Fatalf("Root = %q, want %q", got, want)
	}
}
