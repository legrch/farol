//go:build darwin || linux

package mutation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Real disposable storage only. Host/consent/execution identities are
// fixtures; no child process, shell, app, provider or execution permission exists.
// A second Repository lifetime follows a known Close, not recovery from a crash.
func nativeProcessFixture(t *testing.T) (Root, process.ConnectorScope, process.Intent) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, child := range []string{"mutations", "workspace"} {
		if err := os.Mkdir(filepath.Join(root, child), 0700); err != nil {
			t.Fatal(err)
		}
	}
	physical := func(path string) authority.RootIdentity {
		t.Helper()
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			t.Fatal("invalid disposable directory")
		}
		return authority.RootIdentity{
			Device: strconv.FormatUint(uint64(stat.Dev), 10),
			Inode:  strconv.FormatUint(stat.Ino, 10),
		}
	}
	id := physical(root)
	device, _ := strconv.ParseUint(id.Device, 10, 64)
	inode, _ := strconv.ParseUint(id.Inode, 10, 64)
	binding := Root{
		Path:     root,
		Device:   device,
		Inode:    inode,
		OwnerUID: uint32(os.Geteuid()),
	}
	scope := process.ConnectorScope{
		Host: connector.Host{
			Client:              identity.ChatGPT,
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			BuildID:             "build",
			RuntimeID:           "runtime",
			LaunchDigest:        strings.Repeat("a", 64),
			ConnectorGeneration: 18446744073709551615,
		},
		OwnerID:            "owner",
		ComputerID:         "computer",
		ComputerGeneration: 3,
		Generation:         1,
		CallID:             "call",
	}
	workspace := filepath.Join(root, "workspace")
	intent := process.Intent{OperationID: "operation",
		Binding: authority.Binding{
			Identity: authority.Identity{
				OwnerID:   scope.OwnerID,
				SessionID: "session",
				TaskID:    "execution-scope",
				TaskEpoch: 1,
			},
			ParticipantID: "participant",
			TurnID:        "turn",
		},
		Seal: process.Seal{
			Digest:       strings.Repeat("b", 64),
			WorkspaceID:  "workspace",
			Root:         workspace,
			Cwd:          workspace,
			RootIdentity: physical(workspace),
		},
		Deadline: time.Unix(1700000000, 123456789),
	}
	return binding, scope, intent
}

func openProcessRepository(t *testing.T, root Root) *Repo {
	t.Helper()
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

func reserveProcess(t *testing.T, r *Repo, scope process.ConnectorScope, intent process.Intent, want repoport.ReservationStatus) {
	t.Helper()
	selected, err := r.ConnectorProcessReservation(scope)
	if err != nil {
		t.Fatal(err)
	}
	got, err := selected.ReserveProcess(context.Background(), intent)
	if err != nil || got == nil || got.Status != want || got.Intent.OperationID != intent.OperationID || got.Intent.Binding != intent.Binding || got.Intent.Seal != intent.Seal || !got.Intent.Deadline.Equal(intent.Deadline) {
		t.Fatalf("reservation: %+v, %v", got, err)
	}
}

func processRecord(t *testing.T, root Root) ([]byte, string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root.Path, "mutations"))
	if err != nil || len(entries) != 1 || !entries[0].Type().IsRegular() {
		t.Fatalf("expected one original durable record: %v, %v", entries, err)
	}
	file := filepath.Join(root.Path, "mutations", entries[0].Name())
	info, err := os.Lstat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("record permissions", err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return data, entries[0].Name()
}

func TestNativeConnectorProcessReservationPersistsAcrossKnownClose(t *testing.T) {
	root, scope, intent := nativeProcessFixture(t)
	r := openProcessRepository(t, root)
	reserveProcess(t, r, scope, intent, repoport.Reserved)
	original, name := processRecord(t, root)
	// Independent published operation-key formula: changing the action must not
	// provide another namespace for the same external connector operation.
	key := sha256.Sum256([]byte(`["external-connector-v3","operation","owner","profile","computer"]`))
	if name != hex.EncodeToString(key[:])+".json" {
		t.Fatal("process escaped the existing connector operation namespace")
	}
	var envelope struct {
		Version int    `json:"schemaVersion"`
		Kind    string `json:"kind"`
	}
	if json.Unmarshal(original, &envelope) != nil || envelope.Version != 4 || envelope.Kind != "workspace_connector_process" {
		t.Fatal("record is not the explicit process reservation format")
	}
	reserveProcess(t, r, scope, intent, repoport.Existing)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	next := openProcessRepository(t, root)
	reserveProcess(t, next, scope, intent, repoport.Existing)
	changed := scope
	changed.Host.BackendGeneration = "successor-backend"
	selected, err := next.ConnectorProcessReservation(changed)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := selected.ReserveProcess(context.Background(), intent); err == nil || got != nil {
		t.Fatal("new host identity made retained work executable")
	}
	retained, retainedName := processRecord(t, root)
	if name != retainedName || !bytes.Equal(original, retained) {
		t.Fatal("duplicate or new host changed original durable reservation")
	}
}

func TestNativeConnectorProcessSharesWriteEditOperationFence(t *testing.T) {
	for _, first := range []string{"process", "mutation"} {
		t.Run(first, func(t *testing.T) {
			root, scope, intent := nativeProcessFixture(t)
			r := openProcessRepository(t, root)
			state, err := mutation.NewPrepared(mutation.Binding{
				Identity: mutation.Identity{
					Scope:       mutation.ScopeConnector,
					OperationID: intent.OperationID,
					OwnerID:     scope.OwnerID,
					ProfileID:   scope.Host.ProfileID,
					ComputerID:  scope.ComputerID,
				},
				ComputerGeneration: scope.ComputerGeneration,
				WorkspaceID:        intent.Seal.WorkspaceID,
				RelativePath:       "note.md",
				RequestDigest:      strings.Repeat("c", 64),
				Connector: mutation.ConnectorOrigin{
					Client:              identity.ChatGPT,
					BuildID:             scope.Host.BuildID,
					BackendGeneration:   scope.Host.BackendGeneration,
					RuntimeID:           scope.Host.RuntimeID,
					ConnectorGeneration: scope.Host.ConnectorGeneration,
					SessionID:           intent.Binding.SessionID,
					TaskID:              intent.Binding.TaskID,
					TaskEpoch:           intent.Binding.TaskEpoch,
					ParticipantID:       intent.Binding.ParticipantID,
					TurnID:              intent.Binding.TurnID,
					CallID:              scope.CallID,
					Generation:          scope.Generation,
					Operation:           mutation.WriteKind,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if first == "process" {
				reserveProcess(t, r, scope, intent, repoport.Reserved)
			} else {
				admitted, err := r.AdmitMutation(context.Background(), state)
				if err != nil || admitted.Status != repoport.MutationAdmitted {
					t.Fatal("original mutation reservation", err)
				}
			}
			original, name := processRecord(t, root)
			if first == "process" {
				if got, err := r.AdmitMutation(context.Background(), state); err != nil || got.Status != repoport.MutationHeld || got.Record != nil {
					t.Fatal("process operation ID admitted a write", got, err)
				}
			} else {
				selected, err := r.ConnectorProcessReservation(scope)
				if err != nil {
					t.Fatal(err)
				}
				if got, err := selected.ReserveProcess(context.Background(), intent); err == nil || got != nil {
					t.Fatal("write operation ID admitted a process")
				}
			}
			retained, retainedName := processRecord(t, root)
			if name != retainedName || !bytes.Equal(original, retained) {
				t.Fatal("cross-kind refusal changed original durable record")
			}
		})
	}
}
