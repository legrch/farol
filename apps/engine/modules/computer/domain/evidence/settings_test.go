package evidence

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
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
		"SETTINGS_CORRUPT":       "SETTINGS_CORRUPT",
		"SETTINGS_UNSAFE":        "SETTINGS_UNSAFE",
		"CONFIG_RENAME_REQUIRED": "CONFIG_RENAME_REQUIRED",
		"SETTINGS_READ_FAILED":   "SETTINGS_READ_FAILED",
		"/private/path":          "SETTINGS_READ_FAILED",
		"":                       "SETTINGS_READ_FAILED",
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

// canary stands for what must not leave: a path, a command line, a token and an
// account, each of which the shape of a closed field refuses.
const canary = "CANARY /Users/owner/notes --token sk-live-1 owner@example.test"

func input(t *testing.T, name string) recorded {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name+".input.json"))
	if err != nil {
		t.Fatal(err)
	}
	var in recorded
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	return in
}

// spots lists the places of value: each string, and each object to add to.
func spots(value any, at []any) (out [][]any) {
	switch v := value.(type) {
	case map[string]any:
		out = append(out, append(append([]any{}, at...), "planted"))
		for key := range v {
			out = append(out, spots(v[key], append(append([]any{}, at...), key))...)
		}
	case []any:
		for n := range v {
			out = append(out, spots(v[n], append(append([]any{}, at...), n))...)
		}
	case string:
		out = append(out, at)
	}
	return out
}

func set(value any, spot []any, text string) {
	for _, step := range spot[:len(spot)-1] {
		switch key := step.(type) {
		case string:
			value = value.(map[string]any)[key]
		case int:
			value = value.([]any)[key]
		}
	}
	switch key := spot[len(spot)-1].(type) {
	case string:
		value.(map[string]any)[key] = text
	case int:
		value.([]any)[key] = text
	}
}

// leaks names the members of value that hold the canary.
func leaks(value any, at string) (out []string) {
	switch v := value.(type) {
	case map[string]any:
		for key := range v {
			if strings.Contains(key, "CANARY") {
				out = append(out, at+"."+key)
			}
			out = append(out, leaks(v[key], at+"."+key)...)
		}
	case []any:
		for _, each := range v {
			out = append(out, leaks(each, at+"[]")...)
		}
	case string:
		if strings.Contains(v, "CANARY") {
			out = append(out, at)
		}
	}
	return out
}

func reported(t *testing.T, operations *Operations, settings Settings) []string {
	t.Helper()
	content, err := Report(Facts{}, operations, settings)
	if err != nil {
		t.Fatal(err)
	}
	var report any
	if err := json.Unmarshal(content, &report); err != nil {
		t.Fatal(err)
	}
	return leaks(report, "")
}

// Settings are a file a person can edit. Their schema takes free text for
// names, labels, roles and paths, and none of those are in the report.
func TestNothingPlantedInTheSettingsLeaves(t *testing.T) {
	in := input(t, "verified")
	var shape any
	if err := json.Unmarshal(in.Settings, &shape); err != nil {
		t.Fatal(err)
	}
	taken := 0
	// The second form passes for a path where one is wanted.
	for _, text := range []string{canary, "/" + canary} {
		for _, spot := range spots(shape, nil) {
			var mutated any
			if err := json.Unmarshal(in.Settings, &mutated); err != nil {
				t.Fatal(err)
			}
			set(mutated, spot, text)
			raw, err := json.Marshal(mutated)
			if err != nil {
				t.Fatal(err)
			}
			read, err := document.Read(raw)
			if err != nil {
				continue
			}
			taken++
			if got := reported(t, nil, Settings{Document: read}); len(got) != 0 {
				t.Error(spot, got)
			}
		}
	}
	if taken == 0 {
		t.Fatal("no planted settings were read")
	}
}

func TestReportVerifiesOnlyTheSavedTunnelAndGeneration(t *testing.T) {
	const key = "connectors.secureMcp."
	d := settled(t).With(key+"tunnelId", "tunnel_fixture").With(key+"generation", uint64(2))
	for _, row := range []struct {
		tunnel     string
		generation float64
		want       bool
	}{
		{"tunnel_fixture", 1, false}, {"tunnel_fixture", 3, false}, {"tunnel_other", 2, false}, {"tunnel_fixture", 2, true},
	} {
		saved := d.With(key+"confirmed", object("tunnelId", row.tunnel, "connectorGeneration", row.generation))
		if (Settings{Document: saved}).configuration().Flag("setup.connect.verified") != row.want {
			t.Error(row)
		}
	}
}
