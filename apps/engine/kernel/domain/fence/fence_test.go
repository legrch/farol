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
	if len(f.claimed) != 0 {
		t.Fatalf("invalid claims left %d entries", len(f.claimed))
	}
	if err := f.Claim("op-1"); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := f.Claim("op-1"); !errors.Is(err, ErrReused) {
		t.Fatalf("second claim = %v, want ErrReused", err)
	}
	if len(f.claimed) != 1 {
		t.Fatalf("%d entries, want 1", len(f.claimed))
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
	}
	if len(f.claimed) != n {
		t.Fatalf("%d entries, want %d", len(f.claimed), n)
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
	if len(f.claimed) != 6 {
		t.Fatalf("%d entries, want 6", len(f.claimed))
	}
}

// A claimed entry is a 16-byte digest key inside the map. The map grows in
// steps, so the per-entry cost swings with the entry count: measure the live
// heap at sizes on both sides of those steps and pin the worst one under 64
// bytes.
func TestClaimedEntryStaysCompact(t *testing.T) {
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
		}
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&after)
		perEntry := float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)) / float64(n)
		t.Logf("%d claimed entries: %.1f bytes each", n, perEntry)
		worst = max(worst, perEntry)
		runtime.KeepAlive(f)
		runtime.KeepAlive(ids)
	}
	if worst >= 64 {
		t.Fatalf("worst claimed entry costs %.1f bytes, budget is under 64", worst)
	}
}

func BenchmarkClaim(b *testing.B) {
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
	}
}
