package authority

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
)

func TestAChangeAnswersWhatItsOwnerSaid(t *testing.T) {
	r := &recorder{}
	methods := served(t, r)
	for operation, row := range map[string]struct {
		result service.ApplyResult
		want   string
	}{
		"plain": {service.ApplyResult{Status: service.Done}, `{"status":"done","stopped":false,"recorded":false,` + shownState + `}`},
		"whole": {service.ApplyResult{Status: service.Unknown, Code: "LOST", ConnectorStopped: true, SettingsStopped: true, WorkspaceID: "folder",
			Verified: &capability.AuthorityVerified{Drift: "same"}, Held: service.Held{HeldBy: service.AuthorityChange, Running: "computer.rename"}},
			`{"status":"unknown","code":"LOST","stopped":true,"recorded":true,` + shownState +
				`,"heldBy":"authority-change","running":"computer.rename","workspaceId":"folder","writableByOthers":false,"drift":"same"}`},
		"stopped": {service.ApplyResult{Status: service.Refused, Code: "SETTINGS_INPUT_INVALID", ConnectorStopped: true,
			Verified: &capability.AuthorityVerified{WritableByOthers: true}},
			`{"status":"refused","code":"SETTINGS_INPUT_INVALID","stopped":true,"recorded":false,` + shownState + `,"writableByOthers":true}`},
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
