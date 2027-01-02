package domain

import "testing"

func TestFailureTellsOnlyItsCode(t *testing.T) {
	if got := (&CodexFailure{
		Code:    "CODEX_HOST_INCOMPATIBLE",
		Detail:  "CODEX_HOST_VERSION_INVALID",
		Version: "1.0.0",
	}).Error(); got != "CODEX_HOST_INCOMPATIBLE" {
		t.Fatal(got)
	}
	if got := (*CodexFailure)(nil).Error(); got != "CODEX_HOST_PROBE_FAILED" {
		t.Fatal(got)
	}
}
