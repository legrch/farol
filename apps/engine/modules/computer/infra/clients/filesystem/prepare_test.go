package filesystem

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
)

// An edit that would lose what the owner has on the file is a refusal: the
// target stays and the stage goes.
func TestMutationInjectedMetadataRefusalChangesNothing(t *testing.T) {
	for name, fault := range map[string]func(*fakeMutationFS){
		"before staging": func(f *fakeMutationFS) { f.inspectFault = notKept() },
		"on the stage":   func(f *fakeMutationFS) { f.privateFault = notKept() },
		"while copying":  func(f *fakeMutationFS) { f.keepFault = notKept() },
		"while sealing":  func(f *fakeMutationFS) { f.sealFault = notKept() },
	} {
		t.Run(name, func(t *testing.T) {
			m, f, op := replaceFixture()
			original := f.work.children["note.md"]
			fault(f)
			_, err := m.Mutate(context.Background(), fakeRequest(op))
			nativeCode(t, err, "WORKSPACE_METADATA_NOT_KEPT")
			if f.swaps != 0 || f.work.children["note.md"] != original || string(original.data) != "old" || stageOf(f) != nil {
				t.Fatal("a refused edit left an effect")
			}
			if name == "before staging" && f.mkdirs != 0 {
				t.Fatal("staged before the file was inspected")
			}
		})
	}
}

// A default access list on the folder can take from the owner the mode the
// stage was created with. The stage gets it again and keeps its special bits,
// among them the group a new file takes.
func TestMutationInjectedStageGetsItsModeBack(t *testing.T) {
	for name, given := range map[string]uint32{
		"not searchable": 0600,
		"set-group-ID":   unix.S_ISGID | 0600,
	} {
		t.Run(name, func(t *testing.T) {
			m, f, op := replaceFixture()
			var stage *fakeNode
			f.openFault = func(parent int, name string, _ int) error {
				if stageName(name) && stage == nil {
					stage = f.handles[parent].children[name]
					stage.v.mode = unix.S_IFDIR | given
				}
				return nil
			}
			if _, err := m.Mutate(context.Background(), fakeRequest(op)); err != nil {
				t.Fatal(err)
			}
			if got := stage.v.mode & 07777; got != given&07000|0700 || stageOf(f) != nil {
				t.Fatalf("stage mode %o", got)
			}
		})
	}
}

// A stage its owner cannot even open holds nothing: it is removed.
func TestMutationInjectedUnopenableStageIsRemoved(t *testing.T) {
	m, f, op := replaceFixture()
	f.openFault = func(_ int, name string, _ int) error {
		if stageName(name) {
			return unix.EACCES
		}
		return nil
	}
	_, err := m.Mutate(context.Background(), fakeRequest(op))
	nativeCode(t, err, "WORKSPACE_PATH_REFUSED")
	if stageOf(f) != nil || string(f.work.children["note.md"].data) != "old" {
		t.Fatal("a refused edit left an effect")
	}
}

// The stage is made private before it holds anything.
func TestMutationInjectedStageIsPrivateBeforeContent(t *testing.T) {
	m, f, op := replaceFixture()
	if _, err := m.Mutate(context.Background(), fakeRequest(op)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.privated, []int{0}) {
		t.Fatal("entries in the stage when it was made private:", f.privated)
	}
}

// A new file has nothing to keep.
func TestMutationInjectedNewFileInspectsNothing(t *testing.T) {
	m, f := fakeMutable()
	f.inspectFault, f.privateFault, f.keepFault, f.sealFault = notKept(), notKept(), notKept(), notKept()
	if _, err := m.Mutate(context.Background(), fakeRequest(mutation.Write{
		RelativePath: "note.md",
		Content:      "new",
	})); err != nil {
		t.Fatal(err)
	}
}

// A stage that another account owns is not used.
func TestMutationInjectedForeignStageIsNotUsed(t *testing.T) {
	m, f, op := replaceFixture()
	f.openFault = func(parent int, name string, _ int) error {
		if stageName(name) {
			f.handles[parent].children[name].v.uid = 7
		}
		return nil
	}
	_, err := m.Mutate(context.Background(), fakeRequest(op))
	nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if f.swaps != 0 || string(f.work.children["note.md"].data) != "old" || kept(f) != "an empty stage" {
		t.Fatal("a foreign stage was used or removed")
	}
}
