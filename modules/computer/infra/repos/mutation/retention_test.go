package mutation

import (
	"slices"
	"testing"
)

// The planner needs members; classifyRetained must derive exactly the links and
// protection the planner tests assume, from the stored bytes alone.
func TestClassifyRetainedDerivesTheLinksAndProtectionOfEveryGroupKind(t *testing.T) {
	for _, seed := range []uint64{1, 2, 3, 4, 5, 6} {
		store := newRetentionStore(t, seed, 120)
		names := map[string]bool{}
		for _, e := range store.entries {
			names[e.key] = true
		}
		exists := func(name string) bool { return names[name] }
		var derived []retentionMember
		for n, e := range store.entries {
			rec, err := classifyRetained(store.selection, e.key, e.raw, exists)
			if err != nil {
				t.Fatalf("seed %d record %d: %v", seed, n, err)
			}
			m := store.members[n]
			m.protected, m.links = rec.protected, rec.links
			derived = append(derived, m)
		}
		want := mustPlan(t, eager(), openTrust(), store.members)
		got := mustPlan(t, eager(), openTrust(), derived)
		if !slices.EqualFunc(want.groups, got.groups, func(a, b retentionGroup) bool {
			return slices.Equal(a.keys, b.keys) && a.expire == b.expire && a.age == b.age
		}) || want.prunable != got.prunable {
			t.Fatalf("seed %d: classified members plan differently from the truth", seed)
		}
	}
}

func TestClassifyRetainedRefusesForeignOwnersCorruptBytesAndMisnamedRecords(t *testing.T) {
	store := newRetentionStore(t, 7, 30)
	exists := func(string) bool { return true }
	e := store.entries[0]
	if _, err := classifyRetained(store.selection, e.key, e.raw, exists); err != nil {
		t.Fatal(err)
	}
	other := store.selection
	other.OwnerID = "someone-else"
	if _, err := classifyRetained(other, e.key, e.raw, exists); err == nil {
		t.Fatal("a record of another owner was accepted")
	}
	if _, err := classifyRetained(store.selection, e.key, append([]byte("x"), e.raw...), exists); err == nil {
		t.Fatal("corrupt bytes were accepted")
	}
	if _, err := classifyRetained(store.selection, store.entries[1].key, e.raw, exists); err == nil {
		t.Fatal("a record stored under another record's name was accepted")
	}
	if _, err := classifyRetained(store.selection, e.key, []byte(`{"schemaVersion":99,"kind":"x","record":{}}`), exists); err == nil {
		t.Fatal("an unknown kind was accepted")
	}
}

func TestRetainKindOrdersOutputGroupsAsSwapOnly(t *testing.T) {
	for kind, want := range map[retainKind]bool{retainSingle: false, retainChild: false, retainTerminal: true, retainChunk: true} {
		if kind.swapOnly() != want {
			t.Fatalf("kind %d swapOnly=%v", kind, kind.swapOnly())
		}
	}
}
