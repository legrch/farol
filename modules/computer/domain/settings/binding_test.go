package settings

import (
	"strings"
	"testing"

	connector "github.com/legrch/farol/modules/computer/domain/connector"
)

func TestASeparateCheckWaitsForEveryOtherUnknown(t *testing.T) {
	base := rich(t).
		With("connectors.secureMcp.appVerificationPending", true).
		With("connectors.secureMcp.attachment", nil).
		With("setup.connect.outcomeUnknown", true)
	workspace := docFolder
	scope := connector.SeparateScope{TunnelID: "tunnel_fixture", AppName: "Farol", ConnectorGeneration: 3,
		ComputerGeneration: 4, RuntimeGeneration: strings.Repeat("3", 64), ChallengeSHA256: strings.Repeat("d", 64),
		BuildID: strings.Repeat("c", 64), WorkspaceID: &workspace}
	// The rich document's verification of the folder step selects the folder.
	base = base.With("setup.computer.verified.configRevision", uint64(4)).
		With("setup.computer.verified.workspaceId", docFolder)
	if !Separately(base, scope, scope.BuildID) {
		t.Fatal("the separate check is admitted")
	}
	for _, step := range []string{"computer", "chatgpt", "hosts", "verify"} {
		if Separately(base.With("setup."+step+".outcomeUnknown", true), scope, scope.BuildID) {
			t.Errorf("admitted over an unknown %s step", step)
		}
	}
	if Separately(base.With("computer.pendingEdit", base.At("computer")), scope, scope.BuildID) {
		t.Error("admitted over a pending edit")
	}
}
