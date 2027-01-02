package filesystem

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Both ways of matching a line answer alike.
func TestSearchPureReaderMatchesAsTheSliceDoes(t *testing.T) {
	long := strings.Repeat("a ", searchLongLine)
	lines := []string{"", "a", "abc abc", "xhit", "hit\xffhit", "\xff\xfe", "Ж🌊 hit", "a\rb", "  word  ", "\x00a", "\ufffd", long, long + "hit", "hit" + long, long + "\xff word"}
	patterns := []string{"", "^", "$", "^$", "a*", "x{0}", "hit", "^hit", "hit$", `\bword\b`, `\b`, "Ж|🌊", ".", "\ufffd", "a.{0,5}c", "(?i)HIT", "a$", "[^a ]+"}
	for _, pattern := range patterns {
		expression := regexp.MustCompile(pattern)
		for index, line := range lines {
			want := expression.FindIndex([]byte(line))
			got := expression.FindReaderIndex(&lineReader{
				line:  []byte(line),
				check: func() error { return nil },
			})
			if (want == nil) != (got == nil) || !slices.Equal(want, got) {
				t.Errorf("%q on line %d: %v over a reader, %v over the bytes", pattern, index, got, want)
			}
		}
	}
}

// A file that is one long line is searched no longer than any other, and gives
// its place up.
func TestSearchNativeStopsInsideALongLine(t *testing.T) {
	d := fixture(t)
	put(t, d, "one.json", []byte(strings.Repeat("a", searchFileBytes)))
	gate := &searchGate{
		places: make(chan struct{}, 1),
		lease:  300 * time.Millisecond,
		least:  100 * time.Millisecond,
	}
	w := New(d.Root + "-home")
	w.searches = gate
	began := time.Now()
	out, err := w.Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: "one.json",
		Pattern:      "a.{0,1000}z",
	})
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("the search of one line took %s", took)
	}
	if err != nil || len(out.Matches) != 0 || !out.ScanLimited || len(gate.places) != 0 {
		t.Fatal("a cut search claimed to be whole or kept its place:", out, err, len(gate.places))
	}
}

// The wait is part of the lease: what is left of it is all the search has.
func TestSearchNativeThatWaitedEndsWithItsLease(t *testing.T) {
	d := fixture(t)
	put(t, d, "slow.txt", []byte(strings.Repeat(strings.Repeat("a", 1000)+"\n", 4000)))
	gate := &searchGate{
		places: make(chan struct{}, 1),
		lease:  1500 * time.Millisecond,
		least:  200 * time.Millisecond,
	}
	w := New(d.Root + "-home")
	w.searches = gate
	gate.places <- struct{}{}
	time.AfterFunc(time.Second, func() { <-gate.places })
	began := time.Now()
	out, err := w.Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: "slow.txt",
		Pattern:      "a.{0,1000}z",
	})
	if took := time.Since(began); took < time.Second || took > 3*time.Second {
		t.Errorf("a search that waited a second of a lease of one and a half ended after %s", took)
	}
	if err != nil || !out.ScanLimited {
		t.Fatal("a search cut by its lease claimed to be whole:", out, err)
	}
}
