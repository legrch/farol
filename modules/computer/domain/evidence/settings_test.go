package evidence

import (
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/document"
)

func settled(t *testing.T) *document.Object {
	t.Helper()
	d, err := document.Default("00000001-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A member nobody named stays, wherever the document holds it, and a known name
// that holds something else does not take it along.
func TestSettingsAreAnAllowlist(t *testing.T) {
	d := settled(t).With("general.token", "GENERAL-CANARY").With("computer.name", "NAME-CANARY").
		With("computer.workspaces", []any{object("workspaceId", "w", "label", "LABEL-CANARY", "root", "/ROOT-CANARY",
			"access", "read", "excludedPaths", []any{"/ROOT-CANARY/x"}, "extra", "FOLDER-CANARY")}).
		With("setup.verify.needsAction", "ACTION-CANARY").With("setup.verify.extra", "STEP-CANARY").
		With("general.sidebarDefault", object("nested", "NESTED-CANARY")).
		With("nativeHosts.codex", object("executablePath", "/HOST-CANARY",
			"agentVerification", object("model", "gpt-6-astra", "hostRole", "ROLE-CANARY", "boundedRunning", object("nested", "NESTED-CANARY"))))
	settings := Settings{Document: d}
	got := string(document.Compact(settings.configuration())) + string(document.Compact(settings.verification()))
	if strings.Contains(got, "CANARY") || !strings.Contains(got, `"workspaceCount":1`) ||
		!strings.Contains(got, `"exclusionCount":1`) || !strings.Contains(got, `"status":"partial"`) {
		t.Fatal(got)
	}
	if labels := settings.Labels(); len(labels) != 1 || labels[0].Label != "LABEL-CANARY" || labels[0].WorkspaceID != "w" {
		t.Fatal(labels)
	}
}

func TestUnreadSettingsSayOnlyWhy(t *testing.T) {
	for code, want := range map[string]string{
		"SETTINGS_CORRUPT": "SETTINGS_CORRUPT", "SETTINGS_UNSAFE": "SETTINGS_UNSAFE",
		"CONFIG_RENAME_REQUIRED": "CONFIG_RENAME_REQUIRED", "SETTINGS_READ_FAILED": "SETTINGS_READ_FAILED",
		"/private/path": "SETTINGS_READ_FAILED", "": "SETTINGS_READ_FAILED",
	} {
		settings := Settings{Code: code}
		if got := string(document.Compact(settings.configuration())); got != `{"status":"error","error":"`+want+`"}` {
			t.Fatal(code, got)
		}
		if got := string(document.Compact(settings.verification())); got != `{"status":"settings_unavailable","evidence":null}` {
			t.Fatal(code, got)
		}
		if settings.Labels() != nil {
			t.Fatal("labels of no document")
		}
	}
}

func TestVerificationWithoutAProof(t *testing.T) {
	base := settled(t).With("setup.verify.needsAction", nil)
	for status, d := range map[string]*document.Object{
		"not_configured":  base,
		"needs_action":    base.With("setup.verify.needsAction", "Run it."),
		"unavailable":     base.With("setup.verify.needsAction", "Run it.").With("setup.verify.unavailable", "No host."),
		"outcome_unknown": base.With("setup.verify.unavailable", "No host.").With("setup.verify.outcomeUnknown", true),
	} {
		if got := (Settings{Document: d}).verification().Text("status"); got != status {
			t.Fatal(status, got)
		}
	}
}
