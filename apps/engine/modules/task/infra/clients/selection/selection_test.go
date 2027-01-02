package selection

import (
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/fields"
)

func TestTokenAndIdentifierShapes(t *testing.T) {
	if !fields.Token("gpt-5", 10) || fields.Token("a b", 10) || fields.Token("", 10) || fields.Token("toolongvalue", 4) || fields.Token("a\x7f", 10) {
		t.Fatal("token")
	}
	if !codex.Identifier("proj_1-A") || codex.Identifier("") || codex.Identifier("a.b") || codex.Identifier(strings.Repeat("a", 121)) {
		t.Fatal("providerID")
	}
}

func TestValidSelectionIsAccepted(t *testing.T) {
	if !Valid(testSelection()) {
		t.Fatal("fixture selection rejected")
	}
}

func testSelection() Selection {
	start := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	return Selection{
		FullShell: true,
		Binding: task.Binding{
			Provider:    task.Codex,
			ProfileID:   "fixture-profile",
			HostID:      "selected-host",
			ProjectID:   "saved-project",
			WorkspaceID: "writer",
			Project: task.Root{
				Path:               "/fixture/project",
				Device:             "1",
				Inode:              "10",
				GitCommonDirectory: "/fixture/project/.git",
			},
			Writer: task.Root{
				Path:               "/fixture/writer",
				Device:             "1",
				Inode:              "11",
				GitCommonDirectory: "/fixture/project/.git",
			},
			ModelAlias:   "selected",
			Model:        "fixture-model",
			Effort:       "high",
			ConfigDigest: strings.Repeat("a", 64),
		},
		ExecutablePath:    "/fixture/bin/codex",
		ExecutableSHA256:  strings.Repeat("b", 64),
		SocketPath:        "/fixture/codex.sock",
		ExpectedCodexHome: "/fixture/provider-home",
		ScratchRoot:       "/fixture/scratch",
		Protocol:          "codex-app-server/v2",
		SchemaSHA256:      strings.Repeat("c", 64),
		Sandbox:           "workspace-write",
		ApprovalPolicy:    "never",
		GrantedAt:         start,
		ExpiresAt:         start.Add(time.Hour),
	}
}
