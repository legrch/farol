package settings

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// The answers of other owners carry the settings as they are shown, member for
// member, and only what is held where anything is.
func TestTheSettingsAreShownWhole(t *testing.T) {
	owner := &recorder{}
	shown := func() (out wire.SettingsDocumentState) {
		t.Helper()
		state, err := New(owner).Shown(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		raw, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(state)
		if err != nil || json.Unmarshal(raw, &out) != nil {
			t.Fatal(string(raw), err)
		}
		return out
	}
	held, withheld, content := "SETTINGS_SAVED_ACCESS_HELD", true, encoded
	reason := "executable_integrity"
	owner.shown = settingscap.Shown{
		Document:   small(),
		Assessment: described,
		Folders: access.FolderSet{
			Identified:     2,
			Exclusions:     3,
			FolderLimit:    32,
			ExclusionLimit: 33,
			AddLimit:       31,
			CommandsReady:  true,
			CommandChoices: []string{"none", "workspace", "full"},
			ShellRefusal:   reason,
		},
		Sequence: 18446744073709551615,
		Held:     held,
		Withheld: true,
		Served:   granted(),
	}
	p := granted().Publication
	want := wire.SettingsDocumentState{
		Sequence: "18446744073709551615",
		Document: &content,
		Assessment: &wire.SettingsAssessment{
			BuildId: "build",
			Holds:   wire.SavedHolds{},
			Folders: []wire.FolderAssessment{},
		},
		Steps: &wire.SetupSteps{},
		FolderSet: &wire.FolderSet{
			Identified:     2,
			Exclusions:     3,
			FolderLimit:    32,
			ExclusionLimit: 33,
			AddLimit:       31,
			CommandsReady:  true,
			CommandChoices: []string{"none", "workspace", "full"},
			ShellRefusal:   &reason,
		},
		Held:     &held,
		Withheld: &withheld,
		Served:   "granted",
		Publication: &wire.ComputerAuthorityPublication{
			Fence:              p.Fence,
			StoreRevision:      p.StoreRevision,
			SettingsRevision:   p.SettingsRevision,
			Generation:         p.Generation,
			ApprovalDigest:     p.ApprovalDigest,
			PublishOperationId: p.PublishOperationID,
		},
	}
	if got := shown(); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	owner.shown = settingscap.Shown{
		Error:  "bad \xff text",
		Served: none,
	}
	fault := "bad \uFFFD text"
	if got := shown(); !reflect.DeepEqual(got, wire.SettingsDocumentState{
		Sequence: "0",
		Error:    &fault,
		Served:   "none",
	}) {
		t.Errorf("%+v", got)
	}
}

var described = settings.Assessment{BuildID: "build"}

const assessmentJSON = `"assessment":{"buildId":"build","runtimeCurrent":false,"confirmed":false,"connectorUncertain":false,"folders":[],"taskReady":false,"holds":{"ordinary":false,"recovering":false,"checking":false,"chat":false}}`

func TestRefusalsAndUnknownOutcomesCarryTheirOwnAssessment(t *testing.T) {
	tunnel := "tunnel_named"
	want := settings.Assessment{
		BuildID:            "here",
		RuntimeCurrent:     true,
		Confirmed:          true,
		SelectedApp:        "app",
		ConnectorUncertain: true,
		TaskReady:          true,
		Holds: settings.SavedHolds{
			Ordinary: true,
			Checking: true,
			Chat:     true,
		},
		Folders: []settings.FolderAssessment{{
			WorkspaceID:   "first",
			Checked:       true,
			ReadCandidate: true,
		}, {WorkspaceID: "last"}},
		Recovery: &connector.KeyRecovery{
			Generation: 1 << 63,
			Revision:   1<<64 - 1,
			TunnelID:   &tunnel,
		},
	}
	for _, status := range []settingscap.Status{settingscap.Refused, settingscap.Unknown} {
		answer := answered(settingscap.Outcome{
			Status:     status,
			Document:   small(),
			Assessment: want,
			Sequence:   3,
		})
		if !proto.Equal(answer.State.Assessment, assessment(want)) || answer.State.Sequence != "3" {
			t.Fatal(answer.State)
		}
		data, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(answer.State)
		var shown wire.SettingsDocumentState
		if err != nil || json.Unmarshal(data, &shown) != nil || shown.Assessment.Recovery.Generation != "9223372036854775808" || shown.Assessment.Recovery.Revision != "18446744073709551615" || len(shown.Assessment.Folders) != 2 || shown.Assessment.Folders[1].WorkspaceId != "last" {
			t.Fatal(string(data), err)
		}
		if answered(settingscap.Outcome{
			Status:     status,
			Assessment: want,
			Error:      "bad",
		}).State.Assessment != nil {
			t.Fatal("assessment without a document")
		}
	}
}
