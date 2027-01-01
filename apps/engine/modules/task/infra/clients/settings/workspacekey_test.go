package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestWorkspaceKeyRefusesInvalidNumbersAndDistinguishesIDs(t *testing.T) {
	compare := JSONComparator{}
	if key, err := compare.WorkspaceKey(source.Workspace{RootIdentity: task.SettingsNumber("x")}); key != "" || err == nil {
		t.Fatal(key, err)
	}
	first, err := compare.WorkspaceKey(source.Workspace{WorkspaceID: "a"})
	second, otherErr := compare.WorkspaceKey(source.Workspace{WorkspaceID: "b"})
	if err != nil || otherErr != nil || first >= second {
		t.Fatal(first, second, err, otherErr)
	}
}
