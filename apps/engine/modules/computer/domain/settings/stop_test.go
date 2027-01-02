package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/tests/support/documentfixture"
)

func TestTheStopPlanBindsTheExactDocuments(t *testing.T) {
	d := documentfixture.Rich(t)
	s := Selection{
		EffectID:            "effect",
		ExpectedRevision:    10,
		ExpectedDigest:      DocumentDigest(d),
		ComputerGeneration:  4,
		ConnectorGeneration: 3,
		ConsentDigest:       ConsentDigest(d),
	}
	if !s.Selects(d) {
		t.Fatal("selects")
	}
	for name, other := range map[string]*document.Object{
		"revision":  d.With("revision", uint64(11)),
		"document":  d.With("general.openAtLaunch", "computer"),
		"connector": d.With("connectors.secureMcp.generation", uint64(4)),
	} {
		if s.Selects(other) {
			t.Error(name)
		}
	}
	ruled := d.With("revision", uint64(11)).With("connectors.secureMcp.runtime", nil)
	candidate, ok := s.Stopped(d, ruled)
	if !ok {
		t.Fatal("stopped")
	}
	if _, ok := s.Stopped(d, d); ok {
		t.Fatal("a rule that stopped nothing")
	}
	if _, ok := s.Stopped(d, ruled.With("computer.commands", "none")); ok {
		t.Fatal("stopping changed what the owner approved")
	}
	plan := s.Plan(d, candidate)
	if plan.ExpectedRevision != "10" || plan.NextRevision != "11" || plan.NextDigest != DocumentDigest(candidate) ||
		plan.ComputerGeneration != "4" || plan.ConnectorGeneration != "3" {
		t.Fatalf("%+v", plan)
	}
	if !s.Matches(candidate, candidate, plan) || s.Matches(d, candidate, plan) {
		t.Fatal("matches")
	}
	if receipt := Receipt(plan); receipt.Revision != "11" || receipt.DocumentDigest != plan.NextDigest || receipt.EffectID != "effect" {
		t.Fatalf("%+v", receipt)
	}
}
