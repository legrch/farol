package publication

import (
	"strings"
	"testing"
)

func TestMeasurementIsWellFormedOnlyWithWholeDigests(t *testing.T) {
	digest := strings.Repeat("a", 64)
	control := &Control{
		Kind:             messageKind,
		Protocol:         "codex-app-server/v2",
		BaseSchemaSHA256: digest,
		SchemaSHA256:     digest,
	}
	if !(*Controls)(nil).WellFormed() || !(&Controls{
		ExecutableSHA256: digest,
		Message:          control,
	}).WellFormed() {
		t.Fatal("well formed measurement refused")
	}
	if (&Controls{ExecutableSHA256: "short"}).WellFormed() {
		t.Fatal("short executable digest")
	}
	control.Kind = "kind"
	if (&Controls{
		ExecutableSHA256: digest,
		Interrupt:        control,
	}).WellFormed() {
		t.Fatal("unknown kind")
	}
}
