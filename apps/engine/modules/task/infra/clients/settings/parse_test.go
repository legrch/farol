package settings

import (
	"encoding/json"
	"testing"
)

func TestTypedRelevantShapes(t *testing.T) {
	validRoute := map[string]any{
		"transport":         "codex-shared-proxy/v1",
		"harness":           "codex",
		"socketPath":        "/s",
		"expectedCodexHome": "/h",
		"workspaceId":       "w",
		"projectId":         "p",
		"projectRoot":       "/r",
		"projectIdentity": map[string]any{
			"device": "18446744073709551615",
			"inode":  "9007199254740993",
		},
		"gitCommonDirectory": "/g",
		"execution": map[string]any{
			"sandbox":        "read-only",
			"approvalPolicy": "on-request",
		},
		"computerGeneration": json.Number("1"),
		"hostGeneration":     json.Number("1"),
		"approvedAt":         "time",
		"expiresAt":          json.Number("1"),
	}
	if !route(validRoute) {
		t.Fatal("valid route")
	}
	for key, bad := range map[string]any{
		"execution": nil,
		"projectIdentity": map[string]any{
			"device": json.Number("1"),
			"inode":  "2",
		},
		"hostGeneration": json.Number("9007199254740992"),
		"expiresAt":      json.Number("0"),
		"observeTurnId":  "turn",
		"workspaceId":    false,
		"unexpected":     true,
	} {
		candidate := map[string]any{}
		for k, v := range validRoute {
			candidate[k] = v
		}
		candidate[key] = bad
		if route(candidate) {
			t.Errorf("malformed %s", key)
		}
	}
	if identity(map[string]any{
		"device": "1",
		"inode":  "123456789012345678901",
	}, false) {
		t.Fatal("overlong identity")
	}
	if taskSource(map[string]any{
		"hostGeneration":    json.Number("1"),
		"localVerification": nil,
		"evidence":          nil,
	}) {
		t.Fatal("malformed provenance")
	}
}
