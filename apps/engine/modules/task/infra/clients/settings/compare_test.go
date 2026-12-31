package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCanonicalFormIgnoresMapOrderAndKeepsAbsence(t *testing.T) {
	compare := JSONComparator{}
	projected := func(route map[string]any, excluded []string) capability.TaskSettingsProjection {
		return capability.TaskSettingsProjection{Status: "parsed", NativeHosts: client.TaskCurrentNativeHosts{Route: route},
			Workspaces: []source.Workspace{{WorkspaceID: "writer", ExcludedPaths: excluded}}}
	}
	route := map[string]any{"a": task.SettingsNumber("1"), "b": "text"}
	for name, tc := range map[string]struct {
		candidate capability.TaskSettingsProjection
		want      bool
	}{
		"same":            {projected(map[string]any{"b": "text", "a": task.SettingsNumber("1")}, []string{}), true},
		"number as text":  {projected(map[string]any{"a": "1", "b": "text"}, []string{}), false},
		"absent list":     {projected(route, nil), false},
		"absent route":    {projected(nil, []string{}), false},
		"another element": {projected(route, []string{"/private"}), false},
	} {
		equal, err := compare.Equal(projected(route, []string{}), tc.candidate)
		if err != nil || equal != tc.want {
			t.Error(name, equal, err)
		}
	}
}

func TestCanonicalFormRefusesAnUnencodableValueOnEitherSide(t *testing.T) {
	compare := JSONComparator{}
	broken := capability.TaskSettingsProjection{Setup: client.TaskCurrentSetup{Verified: task.SettingsNumber("not-a-number")}}
	for _, pair := range [][2]capability.TaskSettingsProjection{{broken, {}}, {{}, broken}, {broken, broken}} {
		if equal, err := compare.Equal(pair[0], pair[1]); equal || err == nil {
			t.Fatal(equal, err)
		}
	}
	if key, err := compare.WorkspaceKey(source.Workspace{RootIdentity: task.SettingsNumber("x")}); key != "" || err == nil {
		t.Fatal(key, err)
	}
	first, err := compare.WorkspaceKey(source.Workspace{WorkspaceID: "a"})
	second, otherErr := compare.WorkspaceKey(source.Workspace{WorkspaceID: "b"})
	if err != nil || otherErr != nil || first >= second {
		t.Fatal(first, second, err, otherErr)
	}
}
