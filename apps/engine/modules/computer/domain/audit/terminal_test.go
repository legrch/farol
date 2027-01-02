package audit

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

var reference = Reference{
	Owner:       "computer.process",
	OperationID: "op",
	BuildID:     "build",
	RuntimeID:   "runtime",
	Binding:     "requested",
}

func settled() Fact {
	code := uint32(0)
	return Fact{
		OperationID: "op",
		BuildID:     "build",
		RuntimeID:   "runtime",
		ExitCode:    &code,
		Facts: Facts{
			RootWaited:        true,
			OutputDrained:     true,
			GroupCleanup:      "confirmed",
			DescendantCleanup: "confirmed",
		},
	}
}

func TestOnlyASettledFactOfItsReferenceIsAdmitted(t *testing.T) {
	signalled := settled()
	signalled.ExitCode, signalled.ExitSignal = nil, 9
	if !Admissible(reference, settled()) || !Admissible(reference, signalled) {
		t.Fatal("refused")
	}
	for name, change := range map[string]func(*Fact){
		"another operation": func(f *Fact) { f.OperationID = "other" },
		"another build":     func(f *Fact) { f.BuildID = "other" },
		"another runtime":   func(f *Fact) { f.RuntimeID = "other" },
		"unwaited root":     func(f *Fact) { f.Facts.RootWaited = false },
		"undrained output":  func(f *Fact) { f.Facts.OutputDrained = false },
		"pending group":     func(f *Fact) { f.Facts.GroupCleanup = "pending" },
		"pending child":     func(f *Fact) { f.Facts.DescendantCleanup = "pending" },
		"code above 255":    func(f *Fact) { code := uint32(256); f.ExitCode = &code },
		"code and signal":   func(f *Fact) { f.ExitSignal = 9 },
		"no signal":         func(f *Fact) { f.ExitCode = nil },
		"signal above 128":  func(f *Fact) { f.ExitCode, f.ExitSignal = nil, 129 },
		"damaged details":   func(f *Fact) { f.Damaged = true },
	} {
		fact := settled()
		change(&fact)
		if Admissible(reference, fact) {
			t.Errorf("%s admitted", name)
		}
	}
	other := reference
	other.Owner = "release"
	if Admissible(other, settled()) {
		t.Fatal("another owner")
	}
}

func TestARepeatIsADuplicateOnlyWithTheSameExitAndFacts(t *testing.T) {
	entry, ok := Terminal("i", 1, ChatGPT, reference, settled())
	if !ok || entry.OperationRef.Binding != "accepted" || entry.Kind != "computer.process.terminal" || entry.DurationMs != nil || !About(entry, settled()) {
		t.Fatalf("%+v", entry)
	}
	if Repeat(entry, settled()) != "duplicate" {
		t.Fatal("not a duplicate")
	}
	code := settled()
	other := uint32(1)
	code.ExitCode = &other
	timed := settled()
	timed.Facts.TimedOut = true
	if Repeat(entry, code) != "conflict" || Repeat(entry, timed) != "conflict" {
		t.Fatal("not a conflict")
	}
	away := settled()
	away.RuntimeID = "x"
	if About(entry, away) || About(Entry{}, settled()) {
		t.Fatal("matched another")
	}
}

func TestExcerptsAreWithheldOverTheCap(t *testing.T) {
	long := strings.Repeat("\n", 2048)
	excerpt := Excerpt{
		State: "filtered",
		Text:  &long,
	}
	fact := settled()
	fact.Details = &Details{
		Command: excerpt,
		Stdout:  excerpt,
		Stderr:  excerpt,
	}
	entry, ok := Terminal("i", 1, ChatGPT, reference, fact)
	if !ok || entry.AuditDetails.Stdout.State != "withheld" || *entry.AuditDetails.Stdout.Reason != "entry_limit" || entry.AuditDetails.Stdout.Text != nil {
		t.Fatalf("%+v %v", entry.AuditDetails, ok)
	}
	if Named("b", "r", "o") != (Process{"b", "r", "o"}) {
		t.Fatal("named")
	}
}

func TestAnObservedEndKeepsItsFactsAndReadableExcerpts(t *testing.T) {
	code := 2
	excerpt := process.AuditExcerpt{
		State: "filtered",
		Text:  "out",
	}
	end := process.TerminalAudit{
		OperationID:       "op",
		BuildID:           "b",
		RuntimeID:         "r",
		ExitCode:          &code,
		ExitSignal:        9,
		RootWaited:        true,
		OutputDrained:     true,
		GroupCleanup:      "confirmed",
		DescendantCleanup: "unknown",
		TimedOut:          true,
		AuthorityLost:     true,
	}
	found, available := process.AuditDetails{
		Command: excerpt,
		Stdout:  excerpt,
		Stderr:  excerpt,
	}, true
	fact := TerminalFact(end, found, available)
	want := Facts{
		RootWaited:        true,
		OutputDrained:     true,
		GroupCleanup:      "confirmed",
		DescendantCleanup: "unknown",
		TimedOut:          true,
		AuthorityLost:     true,
	}
	if fact.OperationID != "op" || fact.BuildID != "b" || fact.RuntimeID != "r" || fact.Facts != want || *fact.ExitCode != 2 || fact.ExitSignal != 9 || fact.Damaged || fact.Details == nil || *fact.Details.Stdout.Text != "out" {
		t.Fatalf("%+v", fact)
	}
	found.Stdout.State = "not-a-state"
	if fact = TerminalFact(end, found, available); !fact.Damaged || fact.Details != nil {
		t.Fatalf("%+v", fact)
	}
	end.ExitCode, available = nil, false
	fact = TerminalFact(end, found, available)
	if fact.Damaged || fact.Details == nil || fact.ExitCode != nil {
		t.Fatalf("%+v", fact)
	}
	for _, value := range []Excerpt{fact.Details.Command, fact.Details.Stdout, fact.Details.Stderr} {
		if value.State != "unavailable" || value.Reason == nil || *value.Reason != "filter_unavailable" || value.Text != nil {
			t.Fatal("details nobody can read", value)
		}
	}
}

func TestAnExcerptOmitsEmptyFields(t *testing.T) {
	got := excerptOf(process.AuditExcerpt{
		State: "available",
		Text:  "x",
	})
	if got.State != "available" || got.Reason != nil || got.Text == nil || *got.Text != "x" {
		t.Fatal("excerpt", got)
	}
}
