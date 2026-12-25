package recovery

import (
	"reflect"
	"testing"
)

func TestNamespaceInventories(t *testing.T) {
	if got, want := ComputerNames(), map[string]Kind{"computer-access.json": File, "computer-access.lock": File, ".mutation-writer.lock": File, "mutations": Directory}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ComputerNames() = %v", got)
	}
	for _, name := range []string{
		"computer-stop-prerequisite.json", "computer-stop-prerequisite.present",
		"computer-connection-check-history.json", "computer-connection-check-history.present",
		"computer-connection-check.json", "computer-connection-check.present",
		".computer-access-first.tmp", ".computer-stop-prerequisite-0123456789abcdef0123456789abcdef.tmp",
	} {
		if _, required := ComputerNames()[name]; required || !ComputerExtra(name) {
			t.Errorf("%q: required %v, admitted %v", name, required, ComputerExtra(name))
		}
	}
	for _, name := range []string{
		"computer-access.json", "computer-transition.json", "computer-stop-prerequisite.json.bak", "computer-other.json",
		".computer-access-0.tmp", ".computer-access-first.tmp.bak", ".computer-other-first.tmp", "mutations-leftovers", ".DS_Store", "",
	} {
		if ComputerExtra(name) {
			t.Errorf("ComputerExtra(%q) is admitted", name)
		}
	}
	const (
		ledger, witness, first = "computer-stop-prerequisite.json", "computer-stop-prerequisite.present", ".computer-stop-prerequisite-first.tmp"
		history, seen          = "computer-connection-check-history.json", "computer-connection-check-history.present"
		old, mark              = "computer-connection-check.json", "computer-connection-check.present"
	)
	for _, names := range [][]string{
		nil, {first}, {ledger, witness}, {witness, first}, {ledger, witness, first}, {history, seen},
		{seen, ".computer-connection-check-history-first.tmp"}, {old, mark}, {ledger, witness, history, seen, old, mark},
	} {
		if !ComputerPaired(names) {
			t.Error("refused", names)
		}
	}
	for _, names := range [][]string{
		{ledger}, {witness}, {history}, {seen}, {old}, {mark}, {ledger, first}, {ledger, seen}, {history, witness},
		// A first write of another journal stands for none.
		{witness, ".computer-connection-check-history-first.tmp"}, {seen, first},
		{mark, ".computer-connection-check-first.tmp"}, {ledger, witness, mark},
	} {
		if ComputerPaired(names) {
			t.Error("admitted", names)
		}
	}
	base := map[string]Kind{"chat-lifecycle.claim": File, "chat-lifecycle.json": File, "chat-handoff.claim": File, "chat-results": Directory}
	if got := ChatNames(0); !reflect.DeepEqual(got, base) {
		t.Fatalf("ChatNames(0) = %v", got)
	}
	two := map[string]Kind{"chat-handoff-0001.attempt": File, "chat-handoff-0001.commit": File, "chat-handoff-0002.attempt": File, "chat-handoff-0002.commit": File}
	for name, kind := range base {
		two[name] = kind
	}
	if got := ChatNames(2); !reflect.DeepEqual(got, two) {
		t.Fatalf("ChatNames(2) = %v", got)
	}
	if got := ChatNames(1024); len(got) != 2052 || got["chat-handoff-1024.commit"] != File {
		t.Fatalf("ChatNames(1024) has %d names", len(got))
	}
}
