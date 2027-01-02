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

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/role"
)

const savedOperation = "00000000-0000-4000-8000-0000000000aa"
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
	e := &editor{
		t:      t,
		launch: launch,
		note:   filepath.Join(folder, "note.md"),
	}
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.note, []byte("one new fragment\n"), 0600); err != nil {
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
		Resources: &wire.ComputerDesktopResources{
			Executable: "/synthetic/farol",
			Directory:  "/synthetic",
			Home:       &home,
			Temp:       &home,
		}}))
}

// told observes or acknowledges the result of an edit.
func told[T any](e *editor, method, step, operation string) T {
	e.t.Helper()
	return role.Data[T](e.t, e.runtime.Call(e.t, method, step, wire.FolderResultRequest{
		OperationId:    operation,
		DeadlineMillis: deadline(),
	}))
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
	journalRoot := filepath.Join(e.launch.Profile.Root, "computer")
	var stat syscall.Stat_t
	if err := syscall.Lstat(journalRoot, &stat); err != nil {
		t.Fatal(err)
	}
	log, err := mutationrepo.New(context.Background(), mutationrepo.Root{
		Path:     journalRoot,
		Device:   uint64(stat.Dev),
		Inode:    stat.Ino,
		OwnerUID: stat.Uid,
	})
	if err != nil {
		t.Fatal(err)
	}
	binding := mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeOwnerSettings,
			OperationID: savedOperation,
			OwnerID:     e.launch.OwnerID,
			ProfileID:   e.launch.Profile.ProfileID,
			ComputerID:  e.launch.ComputerID,
		},
		WorkspaceID:        writableFolder,
		RelativePath:       "note.md",
		ComputerGeneration: 1,
		RequestDigest:      strings.Repeat("c", 64),
	}
	beforeHash := strings.Repeat("a", 64)
	record, err := mutation.Rehydrate(binding, mutation.Completed, &mutation.Receipt{
		Operation:    mutation.EditKind,
		RelativePath: binding.RelativePath,
		Bytes:        17,
		Replacements: 1,
		BeforeSHA256: &beforeHash,
		AfterSHA256:  strings.Repeat("b", 64),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	prepared, err := mutation.NewPrepared(binding)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = log.AdmitMutation(context.Background(), prepared); err != nil {
		t.Fatal(err)
	}
	if err = log.SaveMutation(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	log.Close()
	first := role.Start(t, e.launch, role.Generation)
	journal := filepath.Join(e.launch.Profile.Root, "chat", "chat-lifecycle.json")
	before, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	e.serve(first)
	made := told[wire.FolderMutationAnswer](e, "computer.folder.observe", "first", savedOperation)
	if made.Status != "done" || made.Mutation == nil || !made.Mutation.Redelivered {
		t.Fatalf("saved outcome: %+v", made)
	}
	e.holds("one new fragment\n")
	if after, err := os.ReadFile(journal); err != nil || string(after) != string(before) {
		t.Fatal("the owner's edit made a Chat or Task entry", err)
	}

	if err := role.Record(context.Background(), e.launch, first.Retire(t, "handoff-1"), role.Known); err != nil {
		t.Fatal(err)
	}
	e.serve(role.Start(t, role.Next(e.launch, "2"), "generation-2"))
	kept := told[wire.FolderMutationAnswer](e, "computer.folder.observe", "observe", savedOperation)
	if kept.Status != "done" || !reflect.DeepEqual(kept.Mutation, made.Mutation) {
		t.Fatalf("the retained result: %+v %+v, was %+v", kept, kept.Mutation, *made.Mutation)
	}
	if answered := told[wire.FolderAnswer](e, "computer.folder.acknowledge", "acknowledge", savedOperation); answered.Status != "done" {
		t.Fatalf("acknowledge: %+v", answered)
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
	lost := told[wire.FolderMutationAnswer](e, "computer.folder.observe", "observe", savedOperation)
	if lost.Status != "unknown" {
		t.Fatalf("missing journal: %+v", lost)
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
	build, identity := strings.Repeat("c", 64), map[string]any{
		"device": device,
		"inode":  inode,
	}
	saved, err := document.Parse(first.With("computer.pendingEdit", decode(map[string]any{
		"backend":            "go-owner-v2",
		"profileId":          launch.Profile.ProfileID,
		"operationId":        savedOperation,
		"workspaceId":        writableFolder,
		"relativePath":       "note.md",
		"computerGeneration": 1,
		"beforeSha256":       strings.Repeat("a", 64),
		"submittedAt":        "2026-10-04T09:00:00.000Z",
	})).With("computer.workspaces", []any{decode(map[string]any{
		"workspaceId":   writableFolder,
		"root":          root,
		"label":         "Work",
		"access":        "write",
		"excludedPaths": []any{},
		"rootIdentity":  identity,
		"accessCheck": map[string]any{
			"buildId":            build,
			"computerGeneration": 1,
			"verifiedAt":         "2026-10-04T09:00:00.000Z",
			"rootIdentity":       identity,
		},
	})}).With("setup.computer.configured", true).With("setup.computer.reachable", "reachable").With("setup.computer.verified", decode(map[string]any{
		"profile":           "writable-computer/1",
		"configRevision":    1,
		"workspaceId":       writableFolder,
		"runtimeGeneration": "r",
		"buildId":           build,
		"protocol":          "p",
		"verifiedAt":        "2026-10-04T09:00:00.000Z",
	})))
	if err != nil {
		t.Fatal(err)
	}
	files, err := settingsrepo.Open(launch.StateDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.SaveDocument(repoport.SaveDocumentParams{
		Document: saved,
		Fence:    repoport.DocumentFence{},
	}); err != nil {
		t.Fatal(err)
	}
}
