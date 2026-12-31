//go:build darwin || linux

package computerroot_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/role"
)

const writableFolder = "00000000-0000-4000-8000-000000000004"

// editor is a runtime over one verified writable folder, without a process.
type editor struct {
	t       *testing.T
	runtime *role.Runtime
	launch  role.Launch
	note    string
}

func newEditor(t *testing.T) *editor {
	t.Helper()
	launch := role.Stateful(t, role.Mutable(t, role.First(t)))
	folder := filepath.Join(role.Directory(t), "work")
	e := &editor{t: t, launch: launch, note: filepath.Join(folder, "note.md")}
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.note, []byte("one old fragment\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var stat syscall.Stat_t
	if err := syscall.Lstat(folder, &stat); err != nil {
		t.Fatal(err)
	}
	saveWritable(t, launch, folder, strconv.FormatUint(uint64(stat.Dev), 10), strconv.FormatUint(stat.Ino, 10))
	return e
}

// serve starts the runtime of a launch and publishes its settings to it.
func (e *editor) serve(runtime *role.Runtime) {
	e.t.Helper()
	e.runtime = runtime
	role.Data[wire.SettingsDocumentAnswer](e.t, runtime.Call(e.t, "computer.settings.document.publish", "publish", wire.Empty{}))
	home := e.launch.Home
	role.Data[any](e.t, runtime.Call(e.t, "computer.desktop.facts", "facts", wire.ComputerDesktopFactsRequest{Counter: "1",
		Resources: &wire.ComputerDesktopResources{Executable: "/synthetic/farol", Directory: "/synthetic", Home: &home, Temp: &home}}))
}

// preview chooses the note for an edit and answers the edit's operation.
func (e *editor) preview(step string) string {
	e.t.Helper()
	prepared := role.Data[wire.FolderPreviewAnswer](e.t, e.runtime.Call(e.t, "computer.folder.prepare", "prepare-"+step,
		wire.FolderPrepareRequest{WorkspaceId: writableFolder}))
	chosen := role.Data[wire.FolderPreviewAnswer](e.t, e.runtime.Call(e.t, "computer.folder.preview", "preview-"+step,
		wire.FolderPreviewRequest{WorkspaceId: writableFolder, Answer: "chosen", Path: &e.note}))
	if prepared.Status != "done" || chosen.Preview == nil {
		e.t.Fatalf("preview: %+v %+v", prepared, chosen)
	}
	return chosen.Preview.OperationId
}

func (e *editor) apply(step, operation, old, next string) wire.FolderMutationAnswer {
	e.t.Helper()
	return role.Data[wire.FolderMutationAnswer](e.t, e.runtime.Call(e.t, "computer.folder.apply", "apply-"+step,
		wire.FolderApplyRequest{OperationId: operation, OldText: old, NewText: next, DeadlineMillis: deadline()}))
}

// told observes or acknowledges the result of an edit.
func told[T any](e *editor, method, step, operation string) T {
	e.t.Helper()
	return role.Data[T](e.t, e.runtime.Call(e.t, method, step, wire.FolderResultRequest{OperationId: operation, DeadlineMillis: deadline()}))
}

func deadline() string {
	return envelope.Decimal(uint64(time.Now().Add(10 * time.Second).UnixMilli()))
}

func (e *editor) holds(content string) {
	e.t.Helper()
	if held, err := os.ReadFile(e.note); err != nil || string(held) != content {
		e.t.Fatalf("the note holds %q %v", held, err)
	}
}

func (e *editor) records() int {
	e.t.Helper()
	entries, err := os.ReadDir(filepath.Join(e.launch.Profile.Root, "computer", "mutations"))
	if err != nil {
		e.t.Fatal(err)
	}
	return len(entries)
}

func TestAnEditOfTheOwnerKeepsItsResultOverACleanRestart(t *testing.T) {
	e := newEditor(t)
	first := role.Start(t, e.launch, role.Generation)
	journal := filepath.Join(e.launch.Profile.Root, "chat", "chat-lifecycle.json")
	before, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	e.serve(first)
	operation := e.preview("first")
	made := e.apply("first", operation, "old", "new")
	if made.Status != "done" || made.Mutation == nil {
		t.Fatalf("edit: %+v", made)
	}
	e.holds("one new fragment\n")
	if after, err := os.ReadFile(journal); err != nil || string(after) != string(before) {
		t.Fatal("the owner's edit made a Chat or Task entry", err)
	}

	if err := role.Record(context.Background(), e.launch, first.Retire(t, "handoff-1"), role.Known); err != nil {
		t.Fatal(err)
	}
	e.serve(role.Start(t, role.Next(e.launch, "2"), "generation-2"))
	kept := told[wire.FolderMutationAnswer](e, "computer.folder.observe", "observe", operation)
	// The same result, told a second time.
	if made.Mutation.Redelivered {
		t.Fatal("the first answer was a redelivery")
	}
	made.Mutation.Redelivered = true
	if kept.Status != "done" || !reflect.DeepEqual(kept.Mutation, made.Mutation) {
		t.Fatalf("the retained result: %+v %+v, was %+v", kept, kept.Mutation, *made.Mutation)
	}
	if answered := told[wire.FolderAnswer](e, "computer.folder.acknowledge", "acknowledge", operation); answered.Status != "done" {
		t.Fatalf("acknowledge: %+v", answered)
	}
	if again := e.apply("again", operation, "new", "old"); again.Status != "refused" {
		t.Fatalf("the operation ran again: %+v", again)
	}
	e.holds("one new fragment\n")
	if kept := e.records(); kept != 1 {
		t.Fatal("mutation records", kept)
	}
}

func TestAnEditOfUnknownOutcomeBlocksRetirement(t *testing.T) {
	e := newEditor(t)
	runtime, err := role.Open(context.Background(), e.launch, role.Generation)
	if err != nil {
		t.Fatal(err)
	}
	// What the journal could not keep stays unsettled.
	t.Cleanup(func() { _ = runtime.Close() })
	e.serve(runtime)
	operation := e.preview("first")
	if made := e.apply("first", operation, "old", "new"); made.Status != "done" {
		t.Fatalf("edit: %+v", made)
	}
	told[wire.FolderAnswer](e, "computer.folder.acknowledge", "acknowledge", operation)
	// The journal takes no further record, so the next edit cannot settle.
	mutations := filepath.Join(e.launch.Profile.Root, "computer", "mutations")
	if err := os.Chmod(mutations, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(mutations, 0700) })
	if lost := e.apply("second", e.preview("second"), "new", "newest"); lost.Status != "unknown" {
		t.Fatalf("an edit that could not be recorded: %+v", lost)
	}
	prepared := runtime.Prepare(t, "handoff-uncertain")
	acknowledged := runtime.Acknowledge(t, "handoff-uncertain", strings.Repeat("a", 64))
	if prepared.Status != "unknown" || acknowledged.Status != "refused" {
		t.Fatalf("an uncertain edit licensed a successor: %+v %+v", prepared, acknowledged)
	}
	// The claim of the one attempt stays; nothing is published beside it.
	if published := role.Handoff(t, e.launch); !slices.Equal(published, []string{"chat-handoff.claim"}) {
		t.Fatal("the retirement was published before the mutations settled", published)
	}
}

func saveWritable(t *testing.T, launch role.Launch, root, device, inode string) {
	t.Helper()
	first, err := document.Default(launch.ComputerID)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(value any) any {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := document.Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		return decoded
	}
	build, identity := strings.Repeat("c", 64), map[string]any{"device": device, "inode": inode}
	saved, err := document.Parse(first.With("computer.workspaces", []any{decode(map[string]any{
		"workspaceId": writableFolder, "root": root, "label": "Work", "access": "write", "excludedPaths": []any{}, "rootIdentity": identity,
		"accessCheck": map[string]any{"buildId": build, "computerGeneration": 1, "verifiedAt": "2026-10-04T09:00:00.000Z", "rootIdentity": identity},
	})}).With("setup.computer.configured", true).With("setup.computer.reachable", "reachable").With("setup.computer.verified", decode(map[string]any{
		"profile": "writable-computer/1", "configRevision": 1, "workspaceId": writableFolder,
		"runtimeGeneration": "r", "buildId": build, "protocol": "p", "verifiedAt": "2026-10-04T09:00:00.000Z",
	})))
	if err != nil {
		t.Fatal(err)
	}
	files, err := settings.Open(launch.StateDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Save(repo.SaveParams{Document: saved, Fence: repo.DocumentFence{}}); err != nil {
		t.Fatal(err)
	}
}
