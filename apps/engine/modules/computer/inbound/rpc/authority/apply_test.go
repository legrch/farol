package authority

import (
	"testing"

	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestAChangeAnswersWhatItsOwnerSaid(t *testing.T) {
	r := &recorder{}
	methods := served(t, r)
	for operation, row := range map[string]struct {
		result authoritycap.ApplyResult
		want   string
	}{
		"added": {authoritycap.ApplyResult{
			Status:      authoritycap.Done,
			WorkspaceID: "folder",
			Revision:    7,
		},
			`{"status":"done","stopped":false,"recorded":false,` + shownState + `,"workspaceId":"folder","revision":"7"}`},
		"plain": {authoritycap.ApplyResult{Status: authoritycap.Done}, `{"status":"done","stopped":false,"recorded":false,` + shownState + `}`},
		"whole": {authoritycap.ApplyResult{
			Status:           authoritycap.Unknown,
			Code:             "LOST",
			ConnectorStopped: true,
			SettingsStopped:  true,
			Verified:         &connector.AuthorityVerified{Drift: "same"},
			Held: capabilityport.Held{
				HeldBy:  "authority-change",
				Running: "computer.rename",
			},
		},
			`{"status":"unknown","code":"LOST","stopped":true,"recorded":true,` + shownState +
				`,"heldBy":"authority-change","running":"computer.rename","writableByOthers":false,"drift":"same"}`},
		"stopped": {authoritycap.ApplyResult{
			Status:           authoritycap.Refused,
			Code:             "SETTINGS_INPUT_INVALID",
			ConnectorStopped: true,
			Verified:         &connector.AuthorityVerified{WritableByOthers: true},
		},
			`{"status":"refused","code":"SETTINGS_INPUT_INVALID","stopped":true,"recorded":false,` + shownState + `,"writableByOthers":true}`},
		"checked": {authoritycap.ApplyResult{
			Status: authoritycap.Done,
			Found: &settings.Checked{
				Codex: settings.Codex{
					ExecutablePath:   "/secret",
					ExecutableSHA256: "x",
				},
				Version:      "1.2.3",
				Protocol:     "p",
				SchemaSHA256: "s",
				Capabilities: settings.Capabilities{
					DynamicTools: true,
					Compaction:   true,
				},
			},
		},
			`{"status":"done","stopped":false,"recorded":false,` + shownState + `,"codex":{"evidence":{"version":"1.2.3","protocol":"p","executableSha256":"x",` +
				`"schemaSha256":"s","capabilities":{"dynamicTools":true,"correlatedToolCalls":false,"descendantObservation":false,"collabObservation":false,"compaction":true}}}}`},
		"failed": {authoritycap.ApplyResult{
			Status: authoritycap.Done,
			Failed: domain.CodexUnsafe,
		},
			`{"status":"done","stopped":false,"recorded":false,` + shownState + `,"codex":{"code":"CODEX_HOST_EXECUTABLE_UNSAFE"}}`},
	} {
		r.change = row.result
		answers(t, call(t, t.Context(), methods, changeName, operation, renaming), row.want)
	}
}

// Which of the three a body gives, and whether it is one, is the owner's to judge.
func TestACommandWithoutItsChangeReachesItsOwner(t *testing.T) {
	r := answering()
	methods := served(t, r)
	call(t, t.Context(), methods, changeName, "none", `{"command":"{"}`)
	call(t, t.Context(), methods, changeName, "both", `{"command":"{}","add":{},"verify":{"workspaceId":"w"}}`)
	if none, both := r.applied[0], r.applied[1]; none.Command != "{" || none.Change != nil || none.Add != nil || none.Verify != nil ||
		both.Change != nil || both.Add == nil || both.Verify == nil {
		t.Fatalf("%+v", r.applied)
	}
}
