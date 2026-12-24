package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestSetCommandsWithdrawsHistoryWithoutTouchingTheSavedState(t *testing.T) {
	state := bound(3)
	state.Computer.Workspaces[0].GitHistoryApproved = new(true)
	d, err := SetCommands(state, authority.WorkspaceCommands)
	if err != nil || len(d.Folders) != 1 || d.Folders[0].GitHistoryApproved == nil || *d.Folders[0].GitHistoryApproved {
		t.Fatal(d, err)
	}
	if !*state.Computer.Workspaces[0].GitHistoryApproved || state.Computer.Commands != authority.VerificationCommands {
		t.Fatal("the saved state was changed")
	}
}
