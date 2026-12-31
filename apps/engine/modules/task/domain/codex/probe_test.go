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

func TestDelegableAsksForEveryProofButTheFollowUp(t *testing.T) {
	proven := func() Probed {
		p := probed()
		p.Interrupt, p.Unattended = p.Message, p.Message
		p.Followup = Witness{Code: FollowupLacking}
		return p
	}
	if refused := proven().Delegable(); refused != nil {
		t.Fatal(refused)
	}
	for name, change := range map[string]func(*Probed){
		"handoff":    func(p *Probed) { p.Handoff = Witness{Code: HandoffLacking} },
		"message":    func(p *Probed) { p.Message = Witness{Code: MessageLacking} },
		"interrupt":  func(p *Probed) { p.Interrupt = Witness{Code: InterruptLacking} },
		"unattended": func(p *Probed) { p.Unattended = Witness{} },
	} {
		p := proven()
		change(&p)
		if refused := p.Delegable(); refused == nil || refused.Code == "" || refused.Version != p.Version {
			t.Error(name, refused)
		}
	}
	moved := proven()
	moved.Unattended.BaseSchemaSHA256 = "x"
	if got := moved.Joined().Unattended; got != (Witness{Code: TaskSourceChanged}) {
		t.Fatal(got)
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
		"interrupt": {func(*Probed) {}, &SchemaRefusal{interruptProof, InterruptLacking}},
		"message":   {func(p *Probed) { p.Message = lacks(MessageLacking) }, &SchemaRefusal{messageProof, MessageLacking}},
		"followup": {func(p *Probed) { p.Followup, p.Message = lacks(FollowupLacking), lacks(MessageLacking) },
			&SchemaRefusal{followupProof, FollowupLacking}},
		"handoff": {func(p *Probed) { p.Handoff, p.Followup = lacks(TaskSourceUnconfirmed), lacks(FollowupLacking) },
			&SchemaRefusal{handoffProof, TaskSourceUnconfirmed}},
		// A control that nobody asked for refused nothing.
		"no control asked": {func(p *Probed) { p.Message, p.Interrupt = Witness{}, Witness{} }, nil},
	} {
		p := probed()
		tc.change(&p)
		if got := p.Refused(); (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := (&Failure{Code: Incompatible, Detail: CompactionLacking, Version: "1.0.0"}).Refused(); got == nil || *got != (SchemaRefusal{baseProof, CompactionLacking}) {
		t.Error("the baseline", got)
	}
	if got := (&Failure{Code: Incompatible}).Refused(); got == nil || *got != (SchemaRefusal{baseProof, Incompatible}) {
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

func TestStoppableAsksForTheHandoffAndTheInterruptAlone(t *testing.T) {
	proven := func() Probed {
		p := probed()
		p.Interrupt = p.Message
		p.Message, p.Unattended = Witness{Code: MessageLacking}, Witness{}
		p.Followup = Witness{Code: FollowupLacking}
		return p
	}
	if refused := proven().Stoppable(); refused != nil {
		t.Fatal(refused)
	}
	for name, change := range map[string]func(*Probed){
		"handoff":                    func(p *Probed) { p.Handoff = Witness{Code: HandoffLacking} },
		"interrupt":                  func(p *Probed) { p.Interrupt = Witness{Code: InterruptLacking} },
		"interrupt of another base":  func(p *Probed) { p.Interrupt.BaseSchemaSHA256 = "x" },
		"a source that has moved on": func(p *Probed) { p.Followup = Witness{Code: TaskSourceChanged} },
	} {
		p := proven()
		change(&p)
		if refused := p.Stoppable(); refused == nil || refused.Code == "" || refused.Version != p.Version {
			t.Error(name, refused)
		}
	}
}

func TestOnlyACodexProvenToKeepToTheTurnInterrupts(t *testing.T) {
	for version, want := range map[string]bool{
		"0.180.0": true, "0.180.0+build.1": true, "0.180.1": true, "0.181.0-alpha.1": true, "0.1000.0": true, "1.0.0": true,
		"0.179.9": false, "0.177.4": false, "0.18.0": false, "0.180.0-alpha.1": false, "0.180.0-rc.1+build": false,
		"": false, "0.180": false, "0.180.0.1": false, "v0.180.0": false, "0.x.0": false, "99999999999999999999.0.0": false,
	} {
		if got := Interrupts(version); got != want {
			t.Error(version, got)
		}
	}
}
