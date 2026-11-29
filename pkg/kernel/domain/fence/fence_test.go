package fence

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

func TestClaimRefusesInvalidAndReused(t *testing.T) {
	f := New()
	for _, bad := range []string{"", " ", "a b", "a\nb", strings.Repeat("a", 121)} {
		if err := f.Claim(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Claim(%q) = %v, want ErrInvalid", bad, err)
		}
	}
	if f.Len() != 0 {
		t.Fatalf("invalid claims changed Len to %d", f.Len())
	}
	if err := f.Claim("op-1"); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := f.Claim("op-1"); !errors.Is(err, ErrReused) {
		t.Fatalf("second claim = %v, want ErrReused", err)
	}
	if f.Len() != 1 {
		t.Fatalf("Len = %d, want 1", f.Len())
	}
}

func TestStatesNeverRelease(t *testing.T) {
	f := New()
	for _, name := range []string{"pending", "settled", "unknown"} {
		if err := f.Claim(name); err != nil {
			t.Fatal(err)
		}
	}
	f.Settle("settled")
	f.Unknown("unknown")
	want := map[string]State{"pending": Pending, "settled": Settled, "unknown": Unknown, "never": Absent}
	for name, state := range want {
		if got := f.State(name); got != state {
			t.Fatalf("State(%q) = %d, want %d", name, got, state)
		}
	}
	// Every claimed identifier stays refused, whatever its state.
	for _, name := range []string{"pending", "settled", "unknown"} {
		if err := f.Claim(name); !errors.Is(err, ErrReused) {
			t.Fatalf("reclaim %q = %v, want ErrReused", name, err)
		}
	}
}

func TestTransitionsOnlyFromPending(t *testing.T) {
	f := New()
	f.Settle("absent")
	f.Unknown("absent")
	if f.State("absent") != Absent || f.Len() != 0 {
		t.Fatal("settling or marking an unclaimed identifier created an entry")
	}
	if err := f.Claim("a"); err != nil {
		t.Fatal(err)
	}
	f.Unknown("a")
	f.Settle("a")
	if f.State("a") != Unknown {
		t.Fatalf("unknown was downgraded to %d", f.State("a"))
	}
	if err := f.Claim("b"); err != nil {
		t.Fatal(err)
	}
	f.Settle("b")
	f.Unknown("b")
	if f.State("b") != Settled {
		t.Fatalf("settled was changed to %d", f.State("b"))
	}
	f.Settle("")
	f.Unknown("bad id")
	if f.State("") != Absent || f.State("bad id") != Absent {
		t.Fatal("invalid identifier reported a state")
	}
}

func TestNoCapacityBound(t *testing.T) {
	f := New()
	const n = 20000
	for i := 0; i < n; i++ {
		op := fmt.Sprintf("op-%d", i)
		if err := f.Claim(op); err != nil {
			t.Fatalf("claim %d refused: %v", i, err)
		}
		f.Settle(op)
	}
	if f.Len() != n {
		t.Fatalf("Len = %d, want %d", f.Len(), n)
	}
	for _, i := range []int{0, 1023, 1024, 4095, 4096, n - 1} {
		if err := f.Claim(fmt.Sprintf("op-%d", i)); !errors.Is(err, ErrReused) {
			t.Fatalf("old identifier %d = %v, want ErrReused", i, err)
		}
	}
}

func TestDistinctIdentifiersDoNotCollide(t *testing.T) {
	f := New()
	for _, op := range []string{"a", "A", "a.", "ab", "ba", strings.Repeat("a", 120)} {
		if err := f.Claim(op); err != nil {
			t.Fatalf("claim %q: %v", op, err)
		}
	}
	if f.Len() != 6 {
		t.Fatalf("Len = %d, want 6", f.Len())
	}
}

// A settled entry is a 16-byte digest key plus one state byte inside the map.
// The map grows in steps, so the per-entry cost swings with the entry count:
// measure the live heap at sizes on both sides of those steps and pin the
// worst one under 64 bytes.
func TestSettledEntryStaysCompact(t *testing.T) {
	worst := 0.0
	for _, n := range []int{1000, 10000, 30000, 57345, 65537, 100000, 131073} {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf("operation-%024d", i)
		}
		var before, after runtime.MemStats
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&before)
		f := New()
		for _, op := range ids {
			if err := f.Claim(op); err != nil {
				t.Fatal(err)
			}
			f.Settle(op)
		}
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&after)
		perEntry := float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)) / float64(n)
		t.Logf("%d settled entries: %.1f bytes each", n, perEntry)
		worst = max(worst, perEntry)
		runtime.KeepAlive(f)
		runtime.KeepAlive(ids)
	}
	if worst >= 64 {
		t.Fatalf("worst settled entry costs %.1f bytes, budget is under 64", worst)
	}
}

func BenchmarkClaimSettle(b *testing.B) {
	ids := make([]string, b.N)
	for i := range ids {
		ids[i] = fmt.Sprintf("operation-%024d", i)
	}
	f := New()
	b.ReportAllocs()
	b.ResetTimer()
	for _, op := range ids {
		if err := f.Claim(op); err != nil {
			b.Fatal(err)
		}
		f.Settle(op)
	}
}
