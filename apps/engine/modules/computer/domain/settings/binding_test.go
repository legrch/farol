package settings

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The desktop still asks three of these rules for the page and the receipt of an
// app check: its own test replays the same rows (apps/desktop/connector).
func TestAppScopesAnswerLikeTheDesktop(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/app-scope-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Document json.RawMessage            `json:"document"`
		Scope    json.RawMessage            `json:"scope"`
		Bases    map[string]json.RawMessage `json:"bases"`
		Cases    []struct {
			Name       string          `json:"name"`
			Base       string          `json:"base"`
			Set        json.RawMessage `json:"set"`
			Attachment bool            `json:"attachment"`
			Current    bool            `json:"current"`
			Claimable  bool            `json:"claimable"`
			Separate   bool            `json:"separate"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	var scope connector.AppScope
	var separate connector.SeparateScope
	if json.Unmarshal(table.Scope, &scope) != nil || json.Unmarshal(table.Scope, &separate) != nil || !separate.Valid() {
		t.Fatal("scope")
	}
	if len(table.Cases) < 80 {
		t.Fatal("rows are missing", len(table.Cases))
	}
	for _, row := range table.Cases {
		saved := object(t, string(table.Document))
		for _, set := range []json.RawMessage{table.Bases[row.Base], row.Set} {
			changes := object(t, string(set))
			for _, path := range changes.Keys() {
				value, _ := changes.Member(path)
				saved = saved.With(path, value)
			}
		}
		held, err := Held(saved)
		if err != nil {
			t.Fatal(row.Name, err)
		}
		attachment := connector.CurrentAttachment(held, scope.BuildID, nil) != nil
		if attachment != row.Attachment || scope.Current(held) != row.Current ||
			Separately(saved, separate, scope.BuildID) != row.Separate {
			t.Error(row.Name, attachment, scope.Current(held), Separately(saved, separate, scope.BuildID))
		}
		// Only Go claims a Send, so this column is not the desktop's.
		if claimable := scope.Claimable(held); claimable != row.Claimable {
			t.Error(row.Name, "claimable", claimable)
		}
	}
}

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
