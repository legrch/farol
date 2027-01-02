package source

import "testing"

func TestWitnessMustSpeakOfItsHost(t *testing.T) {
	host := map[string]any{
		"executablePath":   "/bin/codex",
		"executableSha256": "a",
		"schemaSha256":     "b",
	}
	seen := map[string]any{
		"executablePath":   "/bin/codex",
		"executableSha256": "a",
		"baseSchemaSha256": "b",
		"status":           "unavailable",
		"code":             "CODEX_HOST_FOLLOWUP_UNAVAILABLE",
	}
	if !witness(seen, host, true) {
		t.Fatal("unavailable witness refused")
	}
	seen["baseSchemaSha256"] = "c"
	if witness(seen, host, true) || local(seen) {
		t.Fatal("accepted a witness of another host")
	}
}
