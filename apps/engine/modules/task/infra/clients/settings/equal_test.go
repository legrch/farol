package settings

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCanonicalFormIgnoresMapOrderAndKeepsAbsence(t *testing.T) {
	compare := JSONComparator{}
	projected := func(route map[string]any, excluded []string) capabilityport.TaskSettingsProjection {
		return capabilityport.TaskSettingsProjection{
			Status:      "parsed",
			NativeHosts: clientport.TaskCurrentNativeHosts{Route: route},
			Workspaces:  []source.Workspace{{WorkspaceID: "writer", ExcludedPaths: excluded}},
		}
	}
	route := map[string]any{
		"a": task.SettingsNumber("1"),
		"b": "text",
	}
	for name, tc := range map[string]struct {
		candidate capabilityport.TaskSettingsProjection
		want      bool
	}{
		"same": {projected(map[string]any{
			"b": "text",
			"a": task.SettingsNumber("1"),
		}, []string{}), true},
		"number as text": {projected(map[string]any{
			"a": "1",
			"b": "text",
		}, []string{}), false},
		"absent list":     {projected(route, nil), false},
		"absent route":    {projected(nil, []string{}), false},
		"another element": {projected(route, []string{"/private"}), false},
	} {
		equal, err := compare.Equal(capabilityport.EqualParams{
			Before:    projected(route, []string{}),
			Candidate: tc.candidate,
		})
		if err != nil || equal != tc.want {
			t.Error(name, equal, err)
		}
	}
}

func TestCanonicalFormRefusesAnUnencodableValueOnEitherSide(t *testing.T) {
	compare := JSONComparator{}
	broken := capabilityport.TaskSettingsProjection{Setup: clientport.TaskCurrentSetup{Verified: task.SettingsNumber("not-a-number")}}
	for _, pair := range [][2]capabilityport.TaskSettingsProjection{{broken, {}}, {{}, broken}, {broken, broken}} {
		if equal, err := compare.Equal(capabilityport.EqualParams{
			Before:    pair[0],
			Candidate: pair[1],
		}); equal || err == nil {
			t.Fatal(equal, err)
		}
	}
}
