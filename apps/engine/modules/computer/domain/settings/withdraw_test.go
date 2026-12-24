package settings

import (
	"errors"
	"testing"
)

func TestWithdrawNeverDropsAnUnknownConnectorState(t *testing.T) {
	state := bound(3)
	folder := state.Computer.Workspaces[0]
	observed := []Observation{{WorkspaceID: "work", Root: folder.Root, RootIdentity: *folder.RootIdentity, AccessCheck: folder.AccessCheck, Verified: state.Step.Verified}}
	for _, connector := range []Connector{
		{Runtime: RuntimeUnknown},
		{Runtime: RuntimeUnknown, ConnectUnknown: true, AppPending: true},
		{Runtime: RuntimeReady, ConnectUnknown: true},
		{Runtime: RuntimeUnreachable, ConnectUnknown: true},
	} {
		d, err := Withdraw(state, observed, connector)
		if !errors.Is(err, ConnectorUnknown) || d.DropRuntime || d.Revision != nil {
			t.Error(connector, d, err)
		}
	}
	for runtime, drops := range map[Runtime]bool{NoRuntime: false, RuntimeReady: true, RuntimeUnreachable: true} {
		d, err := Withdraw(state, observed, Connector{Runtime: runtime})
		if err != nil || d.DropRuntime != drops || d.Revision == nil {
			t.Error(runtime, d, err)
		}
	}
}
