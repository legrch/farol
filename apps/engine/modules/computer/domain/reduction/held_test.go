package reduction

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/tests/support/documentfixture"
)

func TestNothingIsHeldOnlyWithoutBoth(t *testing.T) {
	if !(HeldAccess{}).None() || (HeldAccess{Unknown: true}).None() || (HeldAccess{Reductions: []Reduction{{documentfixture.Rich(t), documentfixture.Rich(t)}}}).None() {
		t.Fatal("what is held is misjudged")
	}
}

func TestReduceCommandsRefusesAGrant(t *testing.T) {
	saved := documentfixture.Rich(t).With("computer.commands", "none")
	proposed := saved.With("computer.commands", "verification").Without("setup.computer.verified")
	got, err := ReduceCommands(func(*document.Object) (*document.Object, error) { return proposed, nil })(saved)
	if err != domain.ErrAuthorityMoved || got != nil {
		t.Fatal("a wider choice changed the saved document", err)
	}
}

func TestFullWithdrawalSurvivesUncertainSave(t *testing.T) {
	before := documentfixture.Rich(t).With("computer.commands", "full")
	for _, value := range []string{"none", "verification", "workspace"} {
		lower := before.With("computer.commands", value)
		withdrawal := Reduction{
			Before:  before,
			Lowered: lower,
		}
		if !OnlyTakes(before, lower) || !withdrawal.Takes(before) {
			t.Fatalf("unheld reduction to %s", value)
		}
		current, err := withdrawal.Over(before)
		if err != nil || current.Text("computer.commands") != value {
			t.Fatal(value, err)
		}
		saved := before.With("computer.commands", "none")
		current, err = withdrawal.Over(saved)
		if err != nil || current.Text("computer.commands") != "none" {
			t.Fatal("restored commands", value, err)
		}
	}
}

func TestSameOffPreservesEvidenceAndSupersedesEarlierGrants(t *testing.T) {
	saved := documentfixture.Rich(t).With("computer.commands", "none").With("setup.computer.outcomeUnknown", true)
	same := func(d *document.Object) (*document.Object, error) { return d, nil }
	off, err := CommandConsent(same, true, nil)(saved)
	if err != nil || !document.Same(off, saved.With("revision", saved.Count("revision")+1).With("computer.commandGeneration", uint64(1))) {
		t.Fatal("Off changed the evidence", err)
	}
	for _, old := range []*uint64{nil, new(uint64(0))} {
		if result, err := CommandConsent(same, false, old)(off); err != domain.ErrAuthorityMoved || result != nil {
			t.Fatal(result, err)
		}
	}
}

func TestHeldAccessIsTheSameInAnyOrder(t *testing.T) {
	d := documentfixture.Rich(t)
	read, none := Taken(d, documentfixture.Refolded(d, "access", "read")), Taken(d, d.With("computer.commands", "none"))
	both := HeldAccess{Reductions: []Reduction{read, none}}
	if !both.Same(HeldAccess{Reductions: []Reduction{none, read}}) {
		t.Error("order counts")
	}
	for name, other := range map[string]HeldAccess{
		"fewer":   {Reductions: []Reduction{read}},
		"unknown": {Reductions: both.Reductions, Unknown: true},
		"nothing": {},
	} {
		if both.Same(other) || other.Same(both) {
			t.Error(name)
		}
	}
}
