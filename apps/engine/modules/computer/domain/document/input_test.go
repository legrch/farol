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
	for _, row := range []struct {
		kind  string
		input string
		want  string
	}{
		{"rename", `{"name":"  Mac  "}`, `{"name":"Mac"}`},
		{"completeCredential", `{"generation":-2,"tunnelId":"t:1"}`, `{"tunnelId":"t:1","generation":-2}`},
		// A kind without a schema answers what came.
		{"remove", `{"workspaceId":"any"}`, `{"workspaceId":"any"}`},
	} {
		if got, err := admitted(t, row.kind, row.input); err != nil || got != row.want {
			t.Errorf("%s: %q %v", row.kind, got, err)
		}
	}
	for _, row := range []struct {
		kind  string
		input string
	}{
		{"rename", `{"name":1}`},
		{"completeCredential", `{"tunnelId":"t","generation":9007199254740992}`},
		{"exclude", `{"workspaceId":"w","excludedPaths":[` + strings.Repeat(`"a",`, 32) + `"a"]}`},
		{"clearCodexRoute", `{"a":1}`},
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

// What a check says of a host is read in its saved shape.
func TestHost(t *testing.T) {
	digest := strings.Repeat("a", 64)
	host := func(change, source string) (string, error) {
		value, err := Decode([]byte(`{"executablePath":"/a","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` +
			digest + `","buildId":"` + digest + `"` + source + change + `}`))
		if err != nil {
			t.Fatal(err)
		}
		read, err := Host(value)
		if err != nil {
			return "", err
		}
		return string(Compact(read)), nil
	}
	const none = `,"taskSource":null`
	want := `{"executablePath":"/a","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest +
		`","buildId":"` + digest + `","taskSource":null}`
	if got, err := host("", none); err != nil || got != want {
		t.Errorf("%s %v", got, err)
	}
	for _, change := range []string{
		`,"version":"1.2"`, `,"protocol":"codex-app-server/v1"`, `,"schemaSha256":"short"`, `,"also":1`, `,"executablePath":"relative"`,
		`,"executablePath":"/a\ud83d"`,
	} {
		if got, err := host(change, none); err == nil {
			t.Errorf("%s read as %s", change, got)
		}
	}
	// The reported source must be there, and of the reported host.
	for _, source := range []string{``, `,"taskSource":{}`} {
		if got, err := host("", source); err == nil {
			t.Errorf("%s read as %s", source, got)
		}
	}
	if _, err := Host(nil); err == nil {
		t.Error("a host was read from nothing")
	}
}

func TestClaudeInput(t *testing.T) {
	const folder = `{"workspaceId":"00000000-0000-4000-8000-000000000001","access":"read"}`
	for _, bad := range []string{
		`{"enabled":true,"folders":[],"commands":"none","generation":2}`,
		`{"enabled":true,"folders":[],"commands":"full"}`,
		`{"enabled":true,"folders":null,"commands":"none"}`,
		`{"enabled":true,"folders":[{"workspaceId":"bad","access":"read"}],"commands":"workspace"}`,
		`{"enabled":true,"folders":[` + folder + `,` + folder + `],"commands":"none"}`,
		`{"folders":[],"commands":"none"}`,
	} {
		if _, err := admitted(t, "claude", bad); err == nil {
			t.Error("accepted", bad)
		}
	}
}
