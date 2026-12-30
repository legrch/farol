package settings

import (
	"encoding/json"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
	"reflect"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"google.golang.org/protobuf/encoding/protojson"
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
	owner.shown = service.SnapshotResult{Document: small(), Folders: access.FolderSet{Identified: 2, Exclusions: 3, FolderLimit: 32, ExclusionLimit: 33, AddLimit: 31, CommandsReady: true, CommandChoices: []string{"none", "workspace", "full"}, ShellRefusal: reason}, Sequence: 18446744073709551615, Held: held, Withheld: true, Served: granted()}
	p := granted().Publication
	want := wire.SettingsDocumentState{Sequence: "18446744073709551615", Document: &content, Steps: &wire.SetupSteps{}, FolderSet: &wire.FolderSet{Identified: 2, Exclusions: 3, FolderLimit: 32, ExclusionLimit: 33, AddLimit: 31, CommandsReady: true, CommandChoices: []string{"none", "workspace", "full"}, ShellRefusal: &reason}, Held: &held, Withheld: &withheld, Served: "granted",
		Publication: &wire.ComputerAuthorityPublication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision,
			Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationId: p.PublishOperationID}}
	if got := shown(); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	owner.shown = service.SnapshotResult{Error: "bad \xff text", Served: none}
	fault := "bad \uFFFD text"
	if got := shown(); !reflect.DeepEqual(got, wire.SettingsDocumentState{Sequence: "0", Error: &fault, Served: "none"}) {
		t.Errorf("%+v", got)
	}
}
