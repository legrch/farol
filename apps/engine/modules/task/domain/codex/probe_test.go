package codex

import "testing"

func probed() Probed {
	return Probed{Path: "/codex", SHA256: "a", Version: "1.0.0", Protocol: Protocol, SchemaSHA256: "b",
		Handoff:  Witness{BaseSchemaSHA256: "b", SchemaSHA256: "c"},
		Followup: Witness{BaseSchemaSHA256: "c", SchemaSHA256: "d"},
		Message:  Witness{BaseSchemaSHA256: "c", SchemaSHA256: "e"}, Interrupt: Witness{Code: InterruptLacking}}
}

func TestJoinedKeepsOnlyProofsThatStandTogether(t *testing.T) {
	moved := Witness{Code: TaskSourceChanged}
	for name, tc := range map[string]struct {
		change func(*Probed)
		want   func(*Probed)
	}{
		"together":               {func(*Probed) {}, func(*Probed) {}},
		"another follow-up base": {func(p *Probed) { p.Followup.BaseSchemaSHA256 = "x" }, func(p *Probed) { p.Handoff, p.Followup, p.Message, p.Interrupt = moved, moved, Witness{}, Witness{} }},
		"a follow-up that moved": {func(p *Probed) { p.Followup = moved }, func(p *Probed) { p.Handoff, p.Followup, p.Message, p.Interrupt = moved, moved, Witness{}, Witness{} }},
		"a follow-up it lacks":   {func(p *Probed) { p.Followup = Witness{Code: FollowupLacking} }, func(p *Probed) { p.Followup = Witness{Code: FollowupLacking} }},
		"another message base":   {func(p *Probed) { p.Message.BaseSchemaSHA256 = "x" }, func(p *Probed) { p.Message = moved }},
		"no handoff": {func(p *Probed) { p.Handoff, p.Followup = Witness{Code: HandoffLacking}, Witness{Code: HandoffLacking} },
			func(p *Probed) {
				p.Handoff, p.Followup, p.Message, p.Interrupt = Witness{Code: HandoffLacking}, Witness{Code: HandoffLacking}, Witness{}, Witness{}
			}},
	} {
		got, want := probed(), probed()
		tc.change(&got)
		tc.want(&want)
		if got = got.Joined(); got != want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestProvesOnlyTheSavedExecutable(t *testing.T) {
	saved := Selected{Path: "/codex", SHA256: "a", Version: "1.0.0", Protocol: Protocol, SchemaSHA256: "b", HandoffSHA256: "c"}
	if !probed().Proves(saved) {
		t.Fatal("the same executable was refused")
	}
	for name, change := range map[string]func(*Probed){
		"path": func(p *Probed) { p.Path = "/other" }, "bytes": func(p *Probed) { p.SHA256 = "x" },
		"version": func(p *Probed) { p.Version = "1.0.1" }, "schema": func(p *Probed) { p.SchemaSHA256 = "x" },
		"handoff": func(p *Probed) { p.Handoff.SchemaSHA256 = "x" }, "no handoff": func(p *Probed) { p.Handoff.Code = HandoffLacking },
	} {
		p := probed()
		if change(&p); p.Proves(saved) {
			t.Error(name, " was taken for the saved one")
		}
	}
}

// The row of the operations log names one proof: the first that refused.
func TestRefusedNamesTheFirstProofThatRefused(t *testing.T) {
	lacks := func(code string) Witness { return Witness{Code: code} }
	for name, tc := range map[string]struct {
		change func(*Probed)
		want   *SchemaRefusal
	}{
		"none":      {func(p *Probed) { p.Interrupt = p.Message }, nil},
		"interrupt": {func(*Probed) {}, &SchemaRefusal{InterruptProof, InterruptLacking}},
		"message":   {func(p *Probed) { p.Message = lacks(MessageLacking) }, &SchemaRefusal{MessageProof, MessageLacking}},
		"followup": {func(p *Probed) { p.Followup, p.Message = lacks(FollowupLacking), lacks(MessageLacking) },
			&SchemaRefusal{FollowupProof, FollowupLacking}},
		"handoff": {func(p *Probed) { p.Handoff, p.Followup = lacks(TaskSourceUnconfirmed), lacks(FollowupLacking) },
			&SchemaRefusal{HandoffProof, TaskSourceUnconfirmed}},
		// A control that nobody asked for refused nothing.
		"no control asked": {func(p *Probed) { p.Message, p.Interrupt = Witness{}, Witness{} }, nil},
	} {
		p := probed()
		tc.change(&p)
		if got := p.Refused(); (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := (&Failure{Code: Incompatible, Detail: CompactionLacking, Version: "1.0.0"}).Refused(); got == nil || *got != (SchemaRefusal{BaseProof, CompactionLacking}) {
		t.Error("the baseline", got)
	}
	if got := (&Failure{Code: Incompatible}).Refused(); got == nil || *got != (SchemaRefusal{BaseProof, Incompatible}) {
		t.Error("a baseline without its check", got)
	}
	for _, code := range []string{CandidateStale, ProbeFailed, SelectionInvalid, ExecutableUnsafe} {
		if (&Failure{Code: code}).Refused() != nil {
			t.Error("a schema refused:", code)
		}
	}
	if (*Failure)(nil).Refused() != nil {
		t.Error("no failure refused")
	}
}

func TestFailureTellsOnlyItsCode(t *testing.T) {
	if got := (&Failure{Code: Incompatible, Detail: VersionInvalid, Version: "1.0.0"}).Error(); got != Incompatible {
		t.Fatal(got)
	}
	if got := (*Failure)(nil).Error(); got != ProbeFailed {
		t.Fatal(got)
	}
}
