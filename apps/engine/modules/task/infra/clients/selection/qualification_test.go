package selection

import (
	"strings"
	"testing"
)

func TestFollowupQualificationBindsWitnessToSelection(t *testing.T) {
	s := testSelection()
	good := FollowupQualification{
		Selection: s,
		Witness: FollowupSchemaWitness{
			Kind:             FollowupSchemaKind,
			Protocol:         s.Protocol,
			BaseSchemaSHA256: s.SchemaSHA256,
			SchemaSHA256:     strings.Repeat("b", 64),
		},
	}
	if !ValidFollowup(good, s) {
		t.Fatal("matching witness rejected")
	}
	for name, mutate := range map[string]func(*FollowupQualification){
		"kind":      func(q *FollowupQualification) { q.Witness.Kind = "other" },
		"protocol":  func(q *FollowupQualification) { q.Witness.Protocol = "other" },
		"base":      func(q *FollowupQualification) { q.Witness.BaseSchemaSHA256 = strings.Repeat("e", 64) },
		"same":      func(q *FollowupQualification) { q.Witness.SchemaSHA256 = s.SchemaSHA256 },
		"digest":    func(q *FollowupQualification) { q.Witness.SchemaSHA256 = "bad" },
		"selection": func(q *FollowupQualification) { q.Selection.ExecutablePath = "/other/codex" },
	} {
		q := good
		mutate(&q)
		if ValidFollowup(q, s) {
			t.Fatalf("%s mismatch accepted", name)
		}
	}
}
