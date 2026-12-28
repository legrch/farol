package selection

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestSelectionNamesEveryBindingFieldOrNothing(t *testing.T) {
	f := newReadFixture()
	want := wire.TaskSelectedCodexReadSelection{Binding: wire.TaskBinding{Provider: "codex", ProfileId: "profile", HostId: "codex", ProjectId: "project", WorkspaceId: "workspace",
		Project:    wire.TaskRoot{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"},
		Writer:     wire.TaskRoot{Path: "/fixture/writer", Device: "3", Inode: "4", GitCommonDirectory: "/fixture/project/.git"},
		ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: strings.Repeat("a", 64)},
		Reference: wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}}
	if got := Selection(f.slot(f.granted)); got == nil || *got != want {
		t.Fatal(got)
	}
	for name, change := range map[string]func(*readFixture){
		"unnameable": func(f *readFixture) { f.published.Reference.ThreadID = "" },
		"provider":   func(f *readFixture) { f.published.Binding.Provider = task.Claude },
	} {
		f := newReadFixture()
		change(f)
		slot := f.slot(f.granted)
		if got := Selection(slot); got != nil || len(serve(t, slot)) != 0 {
			t.Fatal(name, got)
		}
	}
	if got := Selection(f.slotOver("other", f.owner, f.granted)); got != nil {
		t.Fatal(got)
	}
}
