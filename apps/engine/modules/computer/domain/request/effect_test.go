package request

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestFilePolicyRequiresTwoExplicitValidStrings(t *testing.T) {
	for _, tc := range []struct {
		command string
		input   string
		want    bool
	}{
		{`,"filePolicy":""`, `{"filePolicy":""}`, true},
		{`,"filePolicy":"approved-roots-v1"`, `{"filePolicy":"approved-roots-v1"}`, true},
		{"", "{}", false},
		{"", `{"filePolicy":""}`, false},
		{`,"filePolicy":""`, "{}", false},
		{`,"filePolicy":null`, `{"filePolicy":null}`, false},
		{`,"filePolicy":""`, `{"filePolicy":"approved-roots-v1"}`, false},
		{`,"filePolicy":"other"`, `{"filePolicy":"other"}`, false},
	} {
		e := Effect{
			Command: `{"kind":"computer.update-file-policy"` + tc.command + "}",
			Change: &authority.Change{
				Kind:  "policy",
				Input: []byte(tc.input),
			},
		}
		if _, ok := e.Validate(); ok != tc.want {
			t.Errorf("%s over %s: admitted %v", e.Command, tc.input, ok)
		}
	}
}

func TestOneApprovalAtATime(t *testing.T) {
	asked := Effect{
		Command: `{"kind":"computer.add-workspace","selectionId":"a","access":"write"}`,
		Add: &authority.Addition{
			SelectionID: "a",
			Access:      "write",
		},
	}
	if _, ok := asked.Validate(); !ok {
		t.Fatal("matching pick refused")
	}
	asked.Verify = &authority.Verification{WorkspaceID: "a"}
	if _, ok := asked.Validate(); ok {
		t.Fatal("a second effect was ignored")
	}
}

func TestContradictionsCannotSettleAWithdrawal(t *testing.T) {
	for _, row := range []struct {
		command string
		kind    string
		input   string
	}{
		{`{"kind":"computer.update-commands"}`, "commands", `{"commands":"none"}`},
		{`{"kind":"computer.update-commands","commands":"none"}`, "commands", `{"commands":"workspace"}`},
		{`{"kind":"computer.update-git-history","workspaceId":"w"}`, "history", `{"workspaceId":"w","approved":false}`},
		{`{"kind":"computer.update-file-policy","filePolicy":"other"}`, "policy", `{"filePolicy":"approved-roots-v1"}`},
		{`{"kind":"computer.remove-workspace","workspaceId":"a"}`, "remove", `{"workspaceId":"b"}`},
	} {
		asked := Effect{
			Command: row.command,
			Change: &authority.Change{
				Kind:  row.kind,
				Input: []byte(row.input),
			},
		}
		if _, ok := asked.Validate(); ok {
			t.Error(row.command)
		}
	}
	for _, asked := range []Effect{
		{Command: `{"kind":"computer.add-workspace","selectionId":"a"}`, Add: &authority.Addition{SelectionID: "b"}},
		{
			Command: `{"kind":"computer.verify-workspace","workspaceId":"a"}`,
			Verify:  &authority.Verification{WorkspaceID: "b"},
		},
		{
			Command: `{"kind":"host.select-discovered-codex","path":"/a"}`,
			Codex: &settings.CodexChoice{
				Path: "/b",
				Expected: &settings.Codex{
					ExecutablePath:   "/b",
					ExecutableSHA256: "x",
				},
			},
		},
	} {
		if _, ok := asked.Validate(); ok {
			t.Error(asked.Command)
		}
	}
}
