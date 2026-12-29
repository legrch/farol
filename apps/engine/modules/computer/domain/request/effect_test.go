package request

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestOneApprovalAtATime(t *testing.T) {
	asked := Effect{Command: `{"kind":"computer.add-workspace","selectionId":"a","access":"write"}`, Add: &authority.Addition{SelectionID: "a", Access: "write"}}
	if _, ok := asked.Validate(); !ok {
		t.Fatal("matching pick refused")
	}
	asked.Verify = &authority.Verification{WorkspaceID: "a"}
	if _, ok := asked.Validate(); ok {
		t.Fatal("a second effect was ignored")
	}
}

func TestContradictionsCannotSettleAWithdrawal(t *testing.T) {
	for _, row := range []struct{ command, kind, input string }{
		{`{"kind":"computer.update-commands"}`, "commands", `{"commands":"none"}`},
		{`{"kind":"computer.update-commands","commands":"none"}`, "commands", `{"commands":"workspace"}`},
		{`{"kind":"computer.update-git-history","workspaceId":"w"}`, "history", `{"workspaceId":"w","approved":false}`},
		{`{"kind":"computer.update-file-policy","filePolicy":"other"}`, "policy", `{"filePolicy":"approved-roots-v1"}`},
		{`{"kind":"computer.remove-workspace","workspaceId":"a"}`, "remove", `{"workspaceId":"b"}`},
	} {
		asked := Effect{Command: row.command, Change: &authority.Change{Kind: row.kind, Input: []byte(row.input)}}
		if _, ok := asked.Validate(); ok {
			t.Error(row.command)
		}
	}
	for _, asked := range []Effect{
		{Command: `{"kind":"computer.add-workspace","selectionId":"a"}`, Add: &authority.Addition{SelectionID: "b"}},
		{Command: `{"kind":"computer.verify-workspace","workspaceId":"a"}`, Verify: &authority.Verification{WorkspaceID: "b"}},
		{Command: `{"kind":"host.select-discovered-codex","path":"/a"}`, Codex: &settings.CodexChoice{Path: "/b", Expected: &settings.Codex{ExecutablePath: "/b", ExecutableSHA256: "x"}}},
	} {
		if _, ok := asked.Validate(); ok {
			t.Error(asked.Command)
		}
	}
}
