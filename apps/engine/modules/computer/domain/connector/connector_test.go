package connector

import (
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// The order and spelling of every field predate the Go records.
func checkConnectorBytes[T any](t *testing.T, want string) {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(want), &value); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(value)
	if err != nil || string(data) != want {
		t.Fatalf("%T encoded as %s, want %s (%v)", value, data, want, err)
	}
}

const fullSettings = `{"revision":7,"computer":{"generation":7,"workspaces":[{"workspaceId":"x","rootIdentity":{"device":"x","inode":"x"},"accessCheck":{"buildId":"x","computerGeneration":7,"verifiedAt":"x","rootIdentity":{"device":"x","inode":"x"}}}],"verified":{"profile":"p","configRevision":4,"workspaceId":"w","runtimeGeneration":"r","buildId":"b","protocol":"p","verifiedAt":"v"}},"connector":{"generation":7,"profile":"x","tunnelId":"x","tunnelClient":{"executablePath":"x","executableSha256":"x","version":"x","protocol":"x","verifiedAt":"x"},"credential":"x","chatgptApp":{"name":"x","tunnelId":"x","connectorGeneration":7},"runtime":{"state":"x","runtimeGeneration":"x","computerGeneration":7,"buildId":"x","connectorGeneration":7,"observedAt":"x"},"confirmed":{"tunnelId":"x","connectorGeneration":7,"confirmedAt":"x"}},"connect":{"visited":true,"skipped":true,"configured":true,"reachable":"x","needsAction":"x","unavailable":"x","outcomeUnknown":true,"recovery":"x"}}`

func TestSettingsBytes(t *testing.T) {
	checkConnectorBytes[Settings](t, fullSettings)
	checkConnectorBytes[Settings](t, `{"revision":0,"computer":{"generation":0,"workspaces":null,"verified":null},"connector":{"generation":0,"profile":"","tunnelId":null,"tunnelClient":null,"credential":"","runtime":null,"confirmed":null},"connect":{"visited":false,"skipped":false,"configured":false,"reachable":"","needsAction":null,"unavailable":null,"outcomeUnknown":false}}`)
	checkConnectorBytes[Settings](t, `{"revision":0,"computer":{"generation":0,"workspaces":[],"verified":null},"connector":{"generation":0,"profile":"","tunnelId":null,"tunnelClient":null,"credential":"","runtime":null,"confirmed":null},"connect":{"visited":false,"skipped":false,"configured":false,"reachable":"","needsAction":null,"unavailable":null,"outcomeUnknown":false}}`)
	checkConnectorBytes[Settings](t, `{"revision":0,"computer":{"generation":0,"workspaces":[{"workspaceId":"w"}],"verified":null},"connector":{"generation":0,"profile":"","tunnelId":null,"tunnelClient":null,"credential":"","runtime":null,"confirmed":null},"connect":{"visited":false,"skipped":false,"configured":false,"reachable":"","needsAction":null,"unavailable":null,"outcomeUnknown":false}}`)
}

func TestDeltaBytes(t *testing.T) {
	var saved Settings
	if err := json.Unmarshal([]byte(fullSettings), &saved); err != nil {
		t.Fatal(err)
	}
	full := diff(Settings{}, saved)
	cleared := diff(saved, Settings{})
	cleared.Revision = nil
	cleared.Connect = nil
	cleared.Connector.Generation = nil
	cleared.Connector.Credential = nil
	for _, row := range []struct {
		value Delta
		want  string
	}{
		{full, `{"revision":7,"connector":{"generation":7,"tunnelId":"x","tunnelClient":{"executablePath":"x","executableSha256":"x","version":"x","protocol":"x","verifiedAt":"x"},"credential":"x","chatgptApp":{"name":"x","tunnelId":"x","connectorGeneration":7},"runtime":{"state":"x","runtimeGeneration":"x","computerGeneration":7,"buildId":"x","connectorGeneration":7,"observedAt":"x"},"confirmed":{"tunnelId":"x","connectorGeneration":7,"confirmedAt":"x"}},"connect":{"visited":true,"skipped":true,"configured":true,"reachable":"x","needsAction":"x","unavailable":"x","outcomeUnknown":true,"recovery":"x"}}`},
		{Delta{}, `{}`},
		{cleared, `{"connector":{"tunnelId":null,"tunnelClient":null,"chatgptApp":null,"runtime":null,"confirmed":null}}`},
	} {
		if got, err := json.Marshal(row.value); err != nil || string(got) != row.want {
			t.Fatalf("got %s, want %s (%v)", got, row.want, err)
		}
	}
}

func TestTunnelObservationBytes(t *testing.T) {
	checkConnectorBytes[tunnelObservationRow](t, `{"state":"x","runtimeGeneration":"x"}`)
	checkConnectorBytes[tunnelObservationRow](t, `{"state":"","runtimeGeneration":""}`)
}

func TestRefreshBytes(t *testing.T) {
	checkConnectorBytes[refreshRow](t, `{"before":{"settings":`+fullSettings+`,"taskRoute":true,"pendingEdit":true,"computerReachable":"x","computerUnknown":true},"beforeRecord":{"record":1},"after":{"settings":`+fullSettings+`,"taskRoute":true,"pendingEdit":true,"computerReachable":"x","computerUnknown":true},"afterRecord":{"record":1},"workspaceId":"x","buildId":"x"}`)
	checkConnectorBytes[refreshRow](t, `{"before":{"settings":{"revision":0,"computer":{"generation":0,"workspaces":null,"verified":null},"connector":{"generation":0,"profile":"","tunnelId":null,"tunnelClient":null,"credential":"","runtime":null,"confirmed":null},"connect":{"visited":false,"skipped":false,"configured":false,"reachable":"","needsAction":null,"unavailable":null,"outcomeUnknown":false}},"taskRoute":false,"pendingEdit":false,"computerReachable":"","computerUnknown":false},"beforeRecord":null,"after":{"settings":{"revision":0,"computer":{"generation":0,"workspaces":null,"verified":null},"connector":{"generation":0,"profile":"","tunnelId":null,"tunnelClient":null,"credential":"","runtime":null,"confirmed":null},"connect":{"visited":false,"skipped":false,"configured":false,"reachable":"","needsAction":null,"unavailable":null,"outcomeUnknown":false}},"taskRoute":false,"pendingEdit":false,"computerReachable":"","computerUnknown":false},"afterRecord":null,"workspaceId":"","buildId":""}`)
}

func TestLaunchBytes(t *testing.T) {
	checkConnectorBytes[launchRow](t, `{"environment":"x","buildEnvironment":"x","previousRunClean":true,"successor":true,"checked":{"restore":true}}`)
	checkConnectorBytes[launchRow](t, `{"environment":"","buildEnvironment":"","previousRunClean":false,"successor":false,"checked":null}`)
}

func TestStartGateBytes(t *testing.T) {
	checkConnectorBytes[startGateRow](t, `{"originalStopClear":true,"unresolved":true,"withheld":true,"fence":{"status":"x","code":"x","held":true},"running":true,"repair":true}`)
	checkConnectorBytes[startGateRow](t, `{"originalStopClear":false,"fence":null}`)
}

func TestStartFaultBytes(t *testing.T) {
	checkConnectorBytes[startFaultRow](t, `{"stage":"x","code":"x","classified":true,"unknown":true,"observed":"x","withdrawn":true}`)
	checkConnectorBytes[startFaultRow](t, `{"stage":""}`)
}

func TestStartOutcomeBytes(t *testing.T) {
	checkConnectorBytes[startOutcomeRow](t, `{"runtime":"x","credential":"x","refusal":"x"}`)
	checkConnectorBytes[startOutcomeRow](t, `{}`)
}

func TestAttemptBytes(t *testing.T) {
	checkConnectorBytes[attemptRow](t, `{"connectorGeneration":7,"computerGeneration":7,"buildId":"x","launchContractSha256":"x","phase":"x"}`)
	checkConnectorBytes[attemptRow](t, `{"connectorGeneration":0,"computerGeneration":0,"buildId":"","launchContractSha256":"","phase":""}`)
}

func TestIntentBytes(t *testing.T) {
	checkConnectorBytes[Intent](t, `{"buildId":"x","runtimeId":"x","computerGeneration":7,"connectorGeneration":7}`)
	checkConnectorBytes[Intent](t, `{"buildId":"","runtimeId":"","computerGeneration":0,"connectorGeneration":0}`)
}

func TestStopBytes(t *testing.T) {
	checkConnectorBytes[stopRow](t, `{"refusal":"x","purpose":"x","revision":7}`)
	checkConnectorBytes[stopRow](t, `{"purpose":""}`)
}

// Only the desktop replay tables read these inputs and write these answers.
type tunnelObservationRow struct {
	State             string `json:"state"`
	RuntimeGeneration string `json:"runtimeGeneration"`
}

type launchRow struct {
	Environment      string      `json:"environment"`
	BuildEnvironment string      `json:"buildEnvironment"`
	PreviousRunClean bool        `json:"previousRunClean"`
	Successor        bool        `json:"successor"`
	Checked          *checkedRow `json:"checked"`
}

type checkedRow struct {
	Restore bool `json:"restore"`
}

type restorableRow struct {
	Settings          Settings              `json:"settings"`
	TaskRoute         bool                  `json:"taskRoute"`
	PendingEdit       bool                  `json:"pendingEdit"`
	ComputerReachable snapshot.Reachability `json:"computerReachable"`
	ComputerUnknown   bool                  `json:"computerUnknown"`
}

type refreshRow struct {
	Before       restorableRow   `json:"before"`
	BeforeRecord json.RawMessage `json:"beforeRecord"`
	After        restorableRow   `json:"after"`
	AfterRecord  json.RawMessage `json:"afterRecord"`
	WorkspaceID  string          `json:"workspaceId"`
	BuildID      string          `json:"buildId"`
}

type fenceRecoveryRow struct {
	Status string `json:"status"`
	Code   string `json:"code,omitempty"`
	Held   bool   `json:"held,omitempty"`
}

type startGateRow struct {
	OriginalStopClear bool              `json:"originalStopClear"`
	Unresolved        bool              `json:"unresolved,omitempty"`
	Withheld          bool              `json:"withheld,omitempty"`
	Fence             *fenceRecoveryRow `json:"fence"`
	Running           bool              `json:"running,omitempty"`
	Repair            bool              `json:"repair,omitempty"`
}

type startFaultRow struct {
	Stage      StartStage   `json:"stage"`
	Code       string       `json:"code,omitempty"`
	Classified bool         `json:"classified,omitempty"`
	Unknown    bool         `json:"unknown,omitempty"`
	Observed   RuntimeState `json:"observed,omitempty"`
	Withdrawn  bool         `json:"withdrawn,omitempty"`
}

type startOutcomeRow struct {
	Runtime    RuntimeState            `json:"runtime,omitempty"`
	Credential Credential              `json:"credential,omitempty"`
	Refusal    domain.ConnectorRefusal `json:"refusal,omitempty"`
}

type attemptRow struct {
	ConnectorGeneration  uint64 `json:"connectorGeneration"`
	ComputerGeneration   uint64 `json:"computerGeneration"`
	BuildID              string `json:"buildId"`
	LaunchContractSHA256 string `json:"launchContractSha256"`
	Phase                string `json:"phase"`
}

type stopRow struct {
	Refusal  domain.ConnectorRefusal `json:"refusal,omitempty"`
	Purpose  StopPurpose             `json:"purpose"`
	Revision *uint64                 `json:"revision,omitempty"`
}

func (row launchRow) launch() Launch {
	return Launch{
		Environment:      row.Environment,
		BuildEnvironment: row.BuildEnvironment,
		PreviousRunClean: row.PreviousRunClean,
		Successor:        row.Successor,
		Checked:          (*Checked)(row.Checked),
	}
}

func (row startGateRow) gate() StartGate {
	return StartGate{
		OriginalStopClear: row.OriginalStopClear,
		Unresolved:        row.Unresolved,
		Withheld:          row.Withheld,
		Fence:             (*FenceRecovery)(row.Fence),
		Running:           row.Running,
		Repair:            row.Repair,
	}
}

func (row refreshRow) refresh() Refresh {
	return Refresh{
		Before:       Restorable(row.Before),
		BeforeRecord: row.BeforeRecord,
		After:        Restorable(row.After),
		AfterRecord:  row.AfterRecord,
		WorkspaceID:  row.WorkspaceID,
		BuildID:      row.BuildID,
	}
}
