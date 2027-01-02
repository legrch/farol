//go:build darwin || linux

package mutation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
	"github.com/legrch/farol/pkg/descriptor"
)

func settledNativeFixtureForRecords(t *testing.T, entries []settledBytes) Root {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(path, "mutations"), 0700); err != nil {
		t.Fatal(err)
	}
	// Supply the existing writer lock.
	if err := os.WriteFile(filepath.Join(path, writerName), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var s unix.Stat_t
	if err := unix.Lstat(path, &s); err != nil {
		t.Fatal(err)
	}
	root := Root{
		Path:     path,
		Device:   uint64(s.Dev),
		Inode:    s.Ino,
		OwnerUID: s.Uid,
	}
	for _, e := range entries {
		if err := os.WriteFile(filepath.Join(path, "mutations", e.key), e.raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

type settledNativeOriginal struct {
	stat unix.Stat_t
	raw  []byte
	link string
}

func settledNativeSnapshot(t *testing.T, root string) map[string]settledNativeOriginal {
	t.Helper()
	result := make(map[string]settledNativeOriginal)
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		var original settledNativeOriginal
		if err := unix.Lstat(path, &original.stat); err != nil {
			return err
		}
		switch uint32(original.stat.Mode) & unix.S_IFMT {
		case unix.S_IFREG:
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			original.raw = raw
		case unix.S_IFLNK:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			original.link = link
		}
		result[path] = original
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func settledNativePreserved(t *testing.T, root string, before map[string]settledNativeOriginal) {
	t.Helper()
	after := settledNativeSnapshot(t, root)
	if len(before) != len(after) {
		t.Fatal("inspection changed namespace")
	}
	for path, original := range before {
		current, ok := after[path]
		if !ok || !descriptor.Stable(original.stat, current.stat) || !bytes.Equal(original.raw, current.raw) || original.link != current.link {
			t.Fatal("inspection changed or replaced an original", filepath.Base(path))
		}
	}
}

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

// These tests exercise only disposable filesystem storage. The reused
// fixture supplies explicit host, authorization and execution-scope identities;
// terminal observations below are values, never observations of a real child.
// Known Close/reopen is not app, authority, execution, external-effect, recovery
// or power-loss proof. No engine, ordinary Dev, HOME or installed profile is used.
func nativeTerminalValue(scope process.ConnectorScope, intent process.Intent, stdout, stderr []byte) process.Completion {
	code := 7
	return process.Completion{
		Scope:  scope,
		Intent: intent,
		Observation: process.Observation{
			Handle:            "terminal-fixture",
			Root:              process.RootExited,
			Waited:            true,
			ExitCode:          &code,
			GroupCleanup:      process.CleanupConfirmed,
			DescendantCleanup: process.CleanupConfirmed,
			OutputDrained:     true,
			Stdout:            stdout,
			Stderr:            stderr,
			StdoutNext:        uint64(len(stdout)),
			StderrNext:        uint64(len(stderr)),
			StdoutBytes:       uint64(len(stdout)),
			StderrBytes:       uint64(len(stderr)),
		},
	}
}

func nativeTerminalIdentity(v process.Completion) mutation.Identity {
	return mutation.Identity{
		Scope:       mutation.ScopeConnector,
		OperationID: v.Intent.OperationID,
		OwnerID:     v.Scope.OwnerID,
		ProfileID:   v.Scope.Host.ProfileID,
		ComputerID:  v.Scope.ComputerID,
	}
}

func nativeTerminalHash(raw []byte) string {
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func requireNativeTerminal(t *testing.T, r *Repo, want process.Completion) {
	t.Helper()
	got, err := r.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
		Identity: nativeTerminalIdentity(want),
		Client:   want.Scope.Host.Client,
	})
	if err != nil || got == nil {
		t.Fatalf("load complete terminal: %v", err)
	}
	if got.Scope != want.Scope || got.Intent.OperationID != want.Intent.OperationID ||
		got.Intent.Binding != want.Intent.Binding || got.Intent.Seal != want.Intent.Seal || !got.Intent.Deadline.Equal(want.Intent.Deadline) {
		t.Fatal("original scope or intent changed")
	}
	a, b := got.Observation, want.Observation
	if !bytes.Equal(a.Stdout, b.Stdout) || !bytes.Equal(a.Stderr, b.Stderr) {
		t.Fatal("raw binary terminal output changed")
	}
	a.Stdout, a.Stderr, b.Stdout, b.Stderr = nil, nil, nil, nil
	if !reflect.DeepEqual(a, b) {
		t.Fatal("terminal observation metadata changed")
	}
}

// Observe the whole disposable tree through ordinary filesystem APIs, including
// the retained writer lock. Access times are deliberately excluded: reads may
// update them. Bytes, modes, sizes, inode and modification times must not change.
type nativeTerminalFile struct {
	Data    []byte
	Mode    os.FileMode
	Size    int64
	Inode   uint64
	ModTime time.Time
}

func nativeTerminalSnapshot(t *testing.T, root Root) map[string]nativeTerminalFile {
	t.Helper()
	files := make(map[string]nativeTerminalFile)
	err := filepath.WalkDir(root.Path, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || (!info.IsDir() && !info.Mode().IsRegular()) {
			t.Fatalf("unexpected disposable entry: %s", entry.Name())
		}
		observed := nativeTerminalFile{
			Mode:    info.Mode(),
			Size:    info.Size(),
			Inode:   stat.Ino,
			ModTime: info.ModTime(),
		}
		if info.Mode().IsRegular() {
			observed.Data, err = os.ReadFile(path)
			if err != nil {
				return err
			}
		}
		name, err := filepath.Rel(root.Path, path)
		if err != nil {
			return err
		}
		files[name] = observed
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func requireNativeTerminalUnchanged(t *testing.T, root Root, before map[string]nativeTerminalFile) {
	t.Helper()
	if !reflect.DeepEqual(before, nativeTerminalSnapshot(t, root)) {
		t.Fatal("read, refusal or known Close/reopen changed disposable storage")
	}
}

type nativeTerminalChunkDigest struct {
	Offset uint64 `json:"offset"`
	Bytes  uint32 `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// Independently inspect published layout and keys, without importing the private
// codec or using it to manufacture expected output. Every record is accounted for.
func inspectNativeTerminalRecords(t *testing.T, root Root, parent string, reserved []byte, want process.Completion, wantChunks int) []string {
	t.Helper()
	dir := filepath.Join(root.Path, "mutations")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != wantChunks+1 {
		t.Fatalf("want manifest plus %d chunks, got %d: %v", wantChunks, len(entries), err)
	}
	for _, entry := range entries {
		info, err := os.Lstat(filepath.Join(dir, entry.Name()))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 64*1024 {
			t.Fatalf("record is not a private bounded regular file: %s, %v", entry.Name(), err)
		}
	}
	var original struct {
		Record struct {
			Scope  json.RawMessage
			Intent json.RawMessage
		}
	}
	var manifest struct {
		Version int    `json:"schemaVersion"`
		Kind    string `json:"kind"`
		Record  struct {
			Scope  json.RawMessage
			Intent json.RawMessage
			Phase  string
			Stdout []nativeTerminalChunkDigest
			Stderr []nativeTerminalChunkDigest
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, parent))
	if err != nil || json.Unmarshal(raw, &manifest) != nil || json.Unmarshal(reserved, &original) != nil ||
		manifest.Version != 5 || manifest.Kind != "workspace_connector_process_terminal" || manifest.Record.Phase != "terminal" ||
		!bytes.Equal(original.Record.Scope, manifest.Record.Scope) || !bytes.Equal(original.Record.Intent, manifest.Record.Intent) {
		t.Fatal("terminal manifest did not preserve exact original reservation scope/intent", err)
	}
	identityKey, err := json.Marshal([]string{"external-connector-v3", want.Intent.OperationID, want.Scope.OwnerID, want.Scope.Host.ProfileID, want.Scope.ComputerID})
	if err != nil || parent != nativeTerminalHash(identityKey)+".json" {
		t.Fatal("terminal escaped original operation key")
	}
	seen := map[string]bool{parent: true}
	var names []string
	for _, stream := range []struct {
		name string
		data []byte
		list []nativeTerminalChunkDigest
	}{{"stdout", want.Observation.Stdout, manifest.Record.Stdout}, {"stderr", want.Observation.Stderr, manifest.Record.Stderr}} {
		if stream.list == nil || len(stream.list) != (len(stream.data)+32*1024-1)/(32*1024) {
			t.Fatal("unexpected stream chunk count")
		}
		for index, d := range stream.list {
			offset := index * 32 * 1024
			data := stream.data[offset:min(offset+32*1024, len(stream.data))]
			if d.Offset != uint64(offset) || d.Bytes != uint32(len(data)) || d.SHA256 != nativeTerminalHash(data) {
				t.Fatal("manifest chunk digest/offset/size changed")
			}
			keyBytes, err := json.Marshal([]any{"process-output-v5", parent, stream.name, d.Offset, d.SHA256})
			if err != nil {
				t.Fatal(err)
			}
			name := nativeTerminalHash(keyBytes) + ".json"
			if seen[name] {
				t.Fatal("chunk key alias")
			}
			seen[name] = true
			names = append(names, name)
			var chunk struct {
				Version int    `json:"schemaVersion"`
				Kind    string `json:"kind"`
				Record  struct {
					Parent string
					Stream string
					SHA256 string
					Offset uint64
					Data   []byte
				}
			}
			raw, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || json.Unmarshal(raw, &chunk) != nil || chunk.Version != 5 || chunk.Kind != "workspace_connector_process_output" ||
				chunk.Record.Parent != parent || chunk.Record.Stream != stream.name || chunk.Record.Offset != d.Offset ||
				chunk.Record.SHA256 != d.SHA256 || !bytes.Equal(chunk.Record.Data, data) {
				t.Fatal("chunk lost parent/stream/offset/content binding", err)
			}
		}
	}
	if len(names) != wantChunks || len(seen) != len(entries) {
		t.Fatal("unaccounted terminal records")
	}
	return names
}

func requireNativeTerminalFailure(t *testing.T, err error, code string) {
	t.Helper()
	var failure *fault.Failure
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("want known %s, got %v", code, err)
	}
}

func TestNativeProcessTerminalPersistsAcrossKnownClose(t *testing.T) {
	for _, test := range []struct {
		name   string
		stdout int
		stderr int
		chunks int
	}{
		{"empty", 0, 0, 0},
		{"above-64-KiB", 70001, 39001, 5},
		{"full-four-MiB-split-129-chunks", 4*1024*1024 - 1, 1, 129},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, scope, intent := nativeProcessFixture(t)
			r := openProcessRepository(t, root)
			reserveProcess(t, r, scope, intent, repoport.Reserved)
			reserved, parent := processRecord(t, root)
			output := make([]byte, test.stdout+test.stderr)
			for index := range output {
				output[index] = byte(index) // Includes NUL and invalid UTF-8 bytes.
			}
			want := nativeTerminalValue(scope, intent, output[:test.stdout], output[test.stdout:])
			if test.name == "above-64-KiB" {
				want.Observation.ExitCode, want.Observation.ExitSignal = nil, 9
				want.Observation.CancelRequested, want.Observation.TimedOut, want.Observation.AuthorityLost = true, true, true
			}
			want.Observation.OutputLimitReached = test.stdout+test.stderr == 4*1024*1024
			digest, err := r.PublishProcessTerminal(context.Background(), want)
			if err != nil {
				t.Fatal("publish terminal", err)
			}
			inspectNativeTerminalRecords(t, root, parent, reserved, want, test.chunks)
			before := nativeTerminalSnapshot(t, root)
			if digest != nativeTerminalHash(before[filepath.Join("mutations", parent)].Data) {
				t.Fatal("publication digest differs from exact manifest bytes")
			}
			requireNativeTerminal(t, r, want)
			if err := r.Close(); err != nil {
				t.Fatal("known Close", err)
			}
			next := openProcessRepository(t, root)
			requireNativeTerminal(t, next, want)
			requireNativeTerminalUnchanged(t, root, before)
			changed := want.Clone()
			changed.Observation.Handle = "changed-terminal-fixture"
			ack, err := next.PublishProcessTerminal(context.Background(), changed)
			requireNativeTerminalFailure(t, err, "WORKSPACE_MUTATION_TERMINAL_IMMUTABLE")
			if ack != "" {
				t.Fatal("changed terminal acknowledged")
			}
			selected, err := next.ConnectorProcessReservation(scope)
			if err != nil {
				t.Fatal(err)
			}
			receipt, err := selected.ReserveProcess(context.Background(), intent)
			requireNativeTerminalFailure(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
			if receipt != nil {
				t.Fatal("terminal duplicate supplied a reservation or runnable permit")
			}
			requireNativeTerminal(t, next, want)
			requireNativeTerminalUnchanged(t, root, before)
		})
	}
}

func TestNativeProcessTerminalMissingChunkRefusesReadWithoutRepair(t *testing.T) {
	// Independent root; damage only this test's records after a known Close.
	root, scope, intent := nativeProcessFixture(t)
	r := openProcessRepository(t, root)
	reserveProcess(t, r, scope, intent, repoport.Reserved)
	reserved, parent := processRecord(t, root)
	want := nativeTerminalValue(scope, intent, []byte{0, 255, 128}, []byte{254, 0})
	if _, err := r.PublishProcessTerminal(context.Background(), want); err != nil {
		t.Fatal("publish terminal", err)
	}
	chunks := inspectNativeTerminalRecords(t, root, parent, reserved, want, 2)
	if err := r.Close(); err != nil {
		t.Fatal("known Close", err)
	}
	missing := filepath.Join(root.Path, "mutations", chunks[0])
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	before := nativeTerminalSnapshot(t, root)
	next := openProcessRepository(t, root)
	got, err := next.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
		Identity: nativeTerminalIdentity(want),
		Client:   want.Scope.Host.Client,
	})
	requireNativeTerminalFailure(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	if got != nil {
		t.Fatal("missing chunk exposed an absent, partial or complete result")
	}
	if err := next.Close(); err != nil {
		t.Fatal("reader Close", err)
	}
	requireNativeTerminalUnchanged(t, root, before)
	if _, err := os.Lstat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing chunk was repaired", err)
	}
}
