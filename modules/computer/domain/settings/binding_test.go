package settings

import (
	"strings"
	"testing"

	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/document"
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

func TestMarkPendingWritesOnlyOverTheClaimedDocument(t *testing.T) {
	workspace := docFolder
	base := rich(t).
		With("connectors.secureMcp.attachment", nil).
		With("setup.computer.verified.configRevision", uint64(4)).
		With("setup.computer.verified.workspaceId", docFolder).
		With("setup.connect.outcomeUnknown", false)
	scope := connector.AppScope{TunnelID: "tunnel_fixture", ConnectorGeneration: 3, ComputerGeneration: 4,
		RuntimeGeneration: strings.Repeat("3", 64), ChallengeSHA256: strings.Repeat("d", 64),
		BuildID: strings.Repeat("c", 64), WorkspaceID: &workspace}
	separate := connector.SeparateScope{TunnelID: scope.TunnelID, AppName: "Farol", ConnectorGeneration: 3,
		ComputerGeneration: 4, RuntimeGeneration: scope.RuntimeGeneration, ChallengeSHA256: scope.ChallengeSHA256,
		BuildID: scope.BuildID, WorkspaceID: &workspace}
	marked, err := MarkPending(scope, nil)(base)
	if err != nil || !marked.Flag("connectors.secureMcp.appVerificationPending") {
		t.Fatal("the claimed check is marked", err)
	}
	unsettled := base.With("connectors.secureMcp.appVerificationPending", true).With("setup.connect.outcomeUnknown", true)
	if _, err := MarkPending(scope, &separate)(unsettled); err != nil {
		t.Fatal("a separate check is marked beside the earlier one", err)
	}
	for name, refused := range map[string]struct {
		document *document.Object
		separate *connector.SeparateScope
	}{
		"another challenge":   {document: base.With("connectors.secureMcp.challenge.challengeSha256", strings.Repeat("9", 64))},
		"an answered one":     {document: base.With("connectors.secureMcp.challenge", nil)},
		"beside an unsettled": {document: unsettled},
		"separate over a pending edit": {document: unsettled.With("computer.pendingEdit", base.At("computer")),
			separate: &separate},
		"separate with nothing pending": {document: base, separate: &separate},
	} {
		if _, err := MarkPending(scope, refused.separate)(refused.document); err == nil {
			t.Error(name, "was marked")
		}
	}
}
