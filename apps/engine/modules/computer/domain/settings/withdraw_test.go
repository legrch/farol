package settings

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestWithdrawNeverDropsAnUnknownConnectorState(t *testing.T) {
	state := bound(3)
	folder := state.Computer.Workspaces[0]
	observed := []Observation{*state.Evidence(&folder)}
	for _, connector := range []ConnectorRuntime{
		{Runtime: RuntimeUnknown},
		{Runtime: RuntimeUnknown, ConnectUnknown: true},
		{Runtime: RuntimeReady, ConnectUnknown: true},
		{Runtime: RuntimeUnreachable, ConnectUnknown: true},
	} {
		d, err := Withdraw(state, observed, connector)
		if !errors.Is(err, domain.ErrSettingsConnectorUnknown) || d.DropRuntime || d.Revision != nil {
			t.Error(connector, d, err)
		}
	}
	for runtime, drops := range map[Runtime]bool{
		NoRuntime:          false,
		RuntimeReady:       true,
		RuntimeUnreachable: true,
	} {
		d, err := Withdraw(state, observed, ConnectorRuntime{Runtime: runtime})
		if err != nil || d.DropRuntime != drops || d.Revision == nil {
			t.Error(runtime, d, err)
		}
	}
}
