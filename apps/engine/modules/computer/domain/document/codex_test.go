package document

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// Evidence reads Task source evidence as a saved document holds it.
func Evidence(value any) (*Object, error) {
	out, _, ok := taskEvidence(value, true)
	if !ok {
		return nil, domain.ErrDocumentShape
	}
	return out.(*Object), nil
}

func TestEvidenceAgreesWithItself(t *testing.T) {
	digest := func(c string) string { return strings.Repeat(c, 64) }
	side := func(status string, more ...Pair) *Object {
		return New(append([]Pair{{"status", status}, {"executablePath", "/x/codex"},
			{"executableSha256", digest("a")}, {"baseSchemaSha256", digest("b")}}, more...)...)
	}
	handoff := side("supported", Pair{"contract", New(Pair{"projectBoundCreateStatus", true},
		Pair{"schemaSha256", digest("d")}, Pair{"version", "1.2.3"}, Pair{"protocol", "codex-app-server/v2"})})
	absent := side("unavailable", Pair{"code", "CODEX_HOST_FOLLOWUP_UNAVAILABLE"})
	out, err := Evidence(New(Pair{"followup", absent}, Pair{"handoff", handoff}))
	if err != nil {
		t.Fatal(err)
	}
	if got := out.At("handoff").Keys(); got[0] != "executablePath" || got[3] != "status" {
		t.Fatal(got)
	}
	changed := side("unavailable", Pair{"code", "CODEX_HOST_TASK_SOURCE_CHANGED"})
	for name, evidence := range map[string]*Object{
		"one side changed": New(Pair{"handoff", changed}, Pair{"followup", absent}),
		"another host":     New(Pair{"handoff", handoff}, Pair{"followup", absent.With("executablePath", "/y")}),
		"base contract":    New(Pair{"handoff", handoff.With("contract.schemaSha256", digest("b"))}, Pair{"followup", absent}),
	} {
		if _, err := Evidence(evidence); !errors.Is(err, domain.ErrDocumentShape) {
			t.Error(name)
		}
	}
}
