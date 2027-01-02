package audit

import (
	"strconv"
	"testing"
)

const generation = "backend-current"

func started(operation, owner string) Entry {
	ref := Reference{
		Owner:       "computer.process",
		OperationID: operation,
		BuildID:     "build",
		RuntimeID:   "runtime",
		Binding:     "requested",
	}
	if owner != "" {
		ref.BackendGeneration = &owner
	}
	return Entry{
		Kind:      "computer_shell_start",
		Outcome:   "unknown",
		Execution: &Execution{OperationRef: &ref},
	}
}

func ending(operation string) Entry {
	entry := started(operation, generation)
	entry.Kind = "computer.process.terminal"
	return entry
}

func TestOnlyThisGenerationsProcessesAreObserved(t *testing.T) {
	refused := started("refused", generation)
	refused.Outcome = "refused"
	observer := NewObserver(generation)
	entries := []Entry{started("legacy", ""), started("old", "backend-old"), refused, started("current", generation)}
	ref, ok := observer.Next(entries, 0)
	if !ok || ref.OperationID != "current" {
		t.Fatal(ref, ok)
	}
	if _, ok := observer.Next([]Entry{started("done", generation), ending("done")}, 0); ok {
		t.Fatal("an ended process was read")
	}
}

func TestALostReadAndAnUncertainWriteAreNeverRepeated(t *testing.T) {
	for _, result := range []string{"lost", "unknown", "conflict", "recorded"} {
		observer := NewObserver(generation)
		entries := []Entry{started("op", generation)}
		ref, _ := observer.Next(entries, 0)
		if result == "lost" {
			observer.Lost(ref)
		} else {
			observer.Observed(ref, "", result)
		}
		if _, ok := observer.Next(entries, 1<<40); ok {
			t.Errorf("%s was read again", result)
		}
	}
}

func TestAnUnstartedWriteAndAnUnobservedEndBackOff(t *testing.T) {
	observer := NewObserver(generation)
	entries := []Entry{started("op", generation)}
	ref, _ := observer.Next(entries, 0)
	observer.Observed(ref, "", "unavailable")
	if _, ok := observer.Next(entries, 4999); ok {
		t.Fatal("too early")
	}
	now := int64(5000)
	for turn := 2; turn <= 20; turn++ {
		if _, ok := observer.Next(entries, now); !ok {
			t.Fatal("turn", turn)
		}
		if _, ok := observer.Next(entries, now+int64(min(turn, 12))*5000-1); ok {
			t.Fatal("early at turn", turn)
		}
		now += int64(min(turn, 12)) * 5000
	}
}

func TestMoreProcessesThanSlotsRotateAndKeepTheirFences(t *testing.T) {
	observer := NewObserver(generation)
	var entries []Entry
	for n := range observerSlots + 100 {
		entries = append(entries, started("op-"+strconv.Itoa(n), generation))
	}
	first, _ := observer.Next(entries, 0)
	observer.Lost(first)
	seen := map[string]int{first.OperationID: 1}
	for range observerSlots + 200 {
		ref, ok := observer.Next(entries, 0)
		if !ok {
			break
		}
		seen[ref.OperationID]++
	}
	if seen[first.OperationID] != 1 {
		t.Fatal("the fenced read was repeated")
	}
	if len(seen) != len(entries) || len(observer.attempts) > observerSlots {
		t.Fatal(len(seen), len(observer.attempts))
	}
}

func TestASlotIsFreedOnlyOnceTheLogProvesTheEnd(t *testing.T) {
	observer := NewObserver(generation)
	entries := []Entry{started("op", generation)}
	entries[0].Source = string(ChatGPT)
	ref, _ := observer.Next(entries, 0)
	observer.Observed(ref, ChatGPT, "recorded")
	observer.Next(entries, 0)
	if len(observer.attempts) != 1 {
		t.Fatal("freed without proof")
	}
	end := ending("op")
	end.Source = string(Claude)
	observer.Next(append(entries, end), 0)
	if len(observer.attempts) != 1 {
		t.Fatal("another client's end freed the slot")
	}
	end.Source = string(ChatGPT)
	observer.Next(append(entries, end), 0)
	if len(observer.attempts) != 0 || len(observer.admitted) != 0 {
		t.Fatal("not freed")
	}
}

func TestAStartIsTrustedOnlyPastTheDamage(t *testing.T) {
	start := Entry{
		ID:   "later",
		Kind: "computer_shell_start",
	}
	before := Entry{
		ID:   "earlier",
		Kind: "computer_shell_start",
	}
	terminal := Entry{
		ID:   "later",
		Kind: "computer.process.terminal",
	}
	clean := Read{}
	damaged := Read{
		Corrupt:   1,
		Undamaged: map[string]bool{"later": true},
	}
	for name, each := range map[string]struct {
		read  Read
		entry Entry
		want  bool
	}{
		"a clean start":             {clean, before, true},
		"a start before the damage": {damaged, before, false},
		"a start after the damage":  {damaged, start, true},
		"a terminal entry, clean":   {clean, terminal, false},
		"a terminal entry, after":   {damaged, terminal, false},
	} {
		if got := each.read.TrustedStart(each.entry); got != each.want {
			t.Error(name, got)
		}
	}
}
