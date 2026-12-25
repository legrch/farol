package document

import (
	"strings"
	"testing"
)

func admitted(t *testing.T, kind, input string) (string, error) {
	t.Helper()
	value, err := Decode([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Input(kind, value)
	if err != nil {
		return "", err
	}
	return string(Compact(out)), nil
}

// The limits are the ones of the desktop's former schemas.
func TestInput(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for _, row := range []struct{ kind, input, want string }{
		{"rename", `{"name":"  Mac  "}`, `{"name":"Mac"}`},
		{"completeCredential", `{"generation":-2,"tunnelId":"t:1"}`, `{"tunnelId":"t:1","generation":-2}`},
		// A kind without a schema answers what came.
		{"remove", `{"workspaceId":"any"}`, `{"workspaceId":"any"}`},
		{"codexHost", `{"executablePath":"relative","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `"}`,
			`{"executablePath":"relative","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `","taskSource":null}`},
		// What was measured beside a check of Codex.
		{"codexHost", `{"missingPath":"/b","selectedPath":"/l","executablePath":"/a","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `"}`,
			`{"executablePath":"/a","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `","taskSource":null,"selectedPath":"/l","missingPath":"/b"}`},
		{"codexHostFailure", `{"failure":"unreachable","selectedPath":"/l","canonicalPath":"/a"}`, `{"failure":"unreachable","selectedPath":"/l","canonicalPath":"/a"}`},
	} {
		if got, err := admitted(t, row.kind, row.input); err != nil || got != row.want {
			t.Errorf("%s: %q %v", row.kind, got, err)
		}
	}
	for _, row := range []struct{ kind, input string }{
		{"rename", `{"name":1}`},
		{"completeCredential", `{"tunnelId":"t","generation":9007199254740992}`},
		{"exclude", `{"workspaceId":"w","excludedPaths":[` + strings.Repeat(`"a",`, 32) + `"a"]}`},
		{"clearCodexRoute", `{"a":1}`},
		// A control is proven by the schema of its own kind, and nothing else.
		{"codexHost", `{"executablePath":"/a","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `","taskControls":{"interrupt":{"kind":"codex-message-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"` + digest + `","schemaSha256":"` + digest + `"}}}`},
		{"codexHost", `{"executablePath":"/a","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `","taskControls":{"steer":null}}`},
		// A measurement that is missing is absent, not null.
		{"codexHost", `{"executablePath":"/a","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `","missingPath":null}`},
		{"codexHostFailure", `{"failure":"unreachable","canonicalPath":null}`},
		// The reported source must be of the reported host.
		{"codexHost", `{"executablePath":"/a","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `","taskSource":{}}`},
	} {
		if got, err := admitted(t, row.kind, row.input); err == nil {
			t.Errorf("%s %s read as %s", row.kind, row.input, got)
		}
	}
	for _, scalar := range []any{"a", nil, []any{}} {
		if _, err := Input("remove", scalar); err == nil {
			t.Errorf("%v read as an input", scalar)
		}
		if _, err := Input("rename", scalar); err == nil {
			t.Errorf("%v read as a name", scalar)
		}
	}
}
