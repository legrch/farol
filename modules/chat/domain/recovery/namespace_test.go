package recovery

import (
	"reflect"
	"testing"
)

func TestNamespaceInventories(t *testing.T) {
	if got, want := ComputerNames(), map[string]Kind{"computer-access.json": File, "computer-access.lock": File, ".mutation-writer.lock": File, "mutations": Directory}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ComputerNames() = %v", got)
	}
	if _, required := ComputerNames()[ComputerAside]; required || ComputerAside != "mutations-leftovers" {
		t.Fatalf("ComputerAside = %q, required %v", ComputerAside, required)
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
