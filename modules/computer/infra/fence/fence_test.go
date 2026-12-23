package fence

import (
	"slices"
	"strings"
	"testing"
)

func TestReasonsAreClosedAndNamed(t *testing.T) {
	seen := map[string]bool{}
	for _, reason := range reasons {
		if reason == "" || seen[reason] || strings.ToLower(reason) != reason {
			t.Fatal("reason", reason)
		}
		seen[reason] = true
		if got := refuse(reason).Error(); !strings.HasSuffix(got, reason) {
			t.Fatal(got)
		}
	}
	if !slices.Contains(reasons, Confined) {
		t.Fatal("no confinement refusal")
	}
}
