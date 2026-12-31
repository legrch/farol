package codex

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestSourceOnlyInvalidSelectionIsInert(t *testing.T) {
	for _, mode := range []string{"provider", "relative-executable", "hash", "socket-root", "protocol", "schema", "sandbox", "approval", "grant", "root", "missing-boundary", "missing-grant-check", "missing-clock"} {
		t.Run(mode, func(t *testing.T) {
			s := testSelection()
			f := &pipeFixture{selection: s}
			o := Options{Selection: s, Boundary: f, Now: time.Now, Recheck: func(context.Context, task.Binding) error { return nil }}
			switch mode {
			case "provider":
				o.Selection.Binding.Provider = task.Claude
			case "relative-executable":
				o.Selection.ExecutablePath = "bin/codex"
			case "hash":
				o.Selection.ExecutableSHA256 = "not-a-digest"
			case "socket-root":
				o.Selection.SocketPath = "/"
			case "protocol":
				o.Selection.Protocol = "unknown"
			case "schema":
				o.Selection.SchemaSHA256 = ""
			case "sandbox":
				o.Selection.Sandbox = "danger-full-access"
			case "approval":
				o.Selection.ApprovalPolicy = "unknown"
			case "grant":
				o.Selection.ExpiresAt = o.Selection.GrantedAt
			case "root":
				o.Selection.Binding.Writer.Path = "/fixture/../other"
			case "missing-boundary":
				o.Boundary = nil
			case "missing-grant-check":
				o.Recheck = nil
			case "missing-clock":
				o.Now = nil
			}
			if _, err := New(o); !errors.Is(err, domain.ErrInvalid) {
				t.Fatal("invalid selection accepted")
			}
			if f.launches.Load() != 0 || f.checks.Load() != 0 {
				t.Fatal("invalid selection performed OS operations")
			}
		})
	}
}

func TestTokenAndIdentifierShapes(t *testing.T) {
	if !token("gpt-5", 10) || token("a b", 10) || token("", 10) || token("toolongvalue", 4) || token("a\x7f", 10) {
		t.Fatal("token")
	}
	if !modelName("gpt-5.1_x/y") || modelName("gpt 5") || modelName("gpt:5") {
		t.Fatal("modelName")
	}
	if !codex.Identifier("proj_1-A") || codex.Identifier("") || codex.Identifier("a.b") || codex.Identifier(strings.Repeat("a", 121)) {
		t.Fatal("providerID")
	}
	if !canonical("/a/b") || canonical("/") || canonical("a/b") || canonical("/a/../b") || canonical("/a/") {
		t.Fatal("canonical")
	}
}

func TestValidSelectionIsAccepted(t *testing.T) {
	if !testSelection().valid() {
		t.Fatal("fixture selection rejected")
	}
}
