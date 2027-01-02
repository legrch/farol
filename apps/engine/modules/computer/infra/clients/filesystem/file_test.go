package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

func TestSearchPureLinesUTF8AndExcerpt(t *testing.T) {
	s := pureSearch(t, "hit")
	text := "first\r\nhit\v🌊\u2028same\r\n" + strings.Repeat("🌊", 700) + "hit" + strings.Repeat("Ж", 50) + "\n"
	if err := s.lines("Note with spaces 🌊.md", []byte(text)); err != nil {
		t.Fatal(err)
	}
	if len(s.result.Matches) != 2 || s.result.Matches[0].Line != 2 || s.result.Matches[0].Text != "hit�🌊\u2028same" || s.result.Matches[0].Truncated || s.result.Matches[1].Line != 3 || !s.result.Matches[1].Truncated || len([]rune(s.result.Matches[1].Text)) != 500 || !strings.Contains(s.result.Matches[1].Text, "hit") {
		t.Fatalf("line/excerpt %+v", s.result)
	}
	s = pureSearch(t, "^")
	if err := s.lines("empty.md", nil); err != nil || len(s.result.Matches) != 0 {
		t.Fatal("empty input had a line")
	}
	if err := s.lines("lines.md", []byte("\n\n")); err != nil || len(s.result.Matches) != 2 {
		t.Fatal("phantom final LF hit or lost empty lines")
	}
	s = pureSearch(t, "hit")
	s.lines("long.md", []byte(strings.Repeat("a", 600)+"hit"+strings.Repeat("b", 100)))
	if !strings.Contains(s.result.Matches[0].Text, "hit") {
		t.Fatal("long line hid match")
	}
}
func TestSearchPureLimitsAreIndependent(t *testing.T) {
	for _, n := range []int{100, 101} {
		s := pureSearch(t, "hit")
		s.lines("note.md", []byte(strings.Repeat("hit\n", n)))
		if len(s.result.Matches) != 100 || s.result.ResultLimited != (n > 100) || s.result.ScanLimited {
			t.Fatalf("result limit n=%d %+v", n, s.result)
		}
	}
	s := pureSearch(t, "hit")
	s.output = searchOutputBytes - 1
	s.lines("note.md", []byte("hit"))
	if !s.result.ResultLimited || s.result.ScanLimited || len(s.result.Matches) != 0 {
		t.Fatal("lost serialized-byte ceiling")
	}
	s = pureSearch(t, "hit")
	s.lines("first.md", []byte("hit"))
	s.deadline = time.Now().Add(-time.Second)
	if err := s.lines("note.md", []byte("hit")); err != nil || len(s.result.Matches) != 1 || !s.result.ScanLimited || s.result.ResultLimited || !s.stop {
		t.Fatalf("deadline lost what was found or became absence: %+v %v", s.result, err)
	}
	s = pureSearch(t, "hit")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.ctx = ctx
	expectCode(t, s.lines("note.md", []byte("hit")), "WORKSPACE_REQUEST_CANCELLED")
}

// The engine's places are counted in files: a search holds the one it reads
// once, however long its lines are, and copies only what it reports.
func TestSearchNativeHoldsAFileOnce(t *testing.T) {
	d := fixture(t)
	w := New(d.Root + "-home")
	put(t, d, "long.md", []byte(strings.Repeat("a", searchFileBytes-4)+"hit\n"))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	out, err := w.Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: "long.md",
		Pattern:      "hit",
	})
	runtime.ReadMemStats(&after)
	if err != nil || len(out.Matches) != 1 || !out.Matches[0].Truncated {
		t.Fatalf("search: %+v %v", out, err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > searchFileBytes*5/4 {
		t.Fatalf("a search of a %d byte file allocated %d", searchFileBytes, allocated)
	}
}

func TestSearchNativeOutputByteBudget(t *testing.T) {
	d := fixture(t)
	// Names and the full path stay below macOS NAME_MAX/PATH_MAX. Three Unicode
	// components plus the excerpts still exhaust the ASCII-escaped response
	// budget before the 100-result ceiling.
	parts := make([]string, 3)
	for i := range parts {
		parts[i] = strings.Repeat("🌊", 50)
	}
	nested := filepath.Join(append([]string{d.Root}, parts...)...)
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	long := "note.md"
	text := strings.Repeat(strings.Repeat("🌊", 490)+"hit\n", 100)
	if err := os.WriteFile(filepath.Join(nested, long), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := New(d.Root+"-home").Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: ".",
		Pattern:      "hit",
	})
	if err != nil || !out.ResultLimited || out.ScanLimited || len(out.Matches) >= 100 || len(out.Matches) == 0 {
		t.Fatalf("serialized bound: %+v %v", out, err)
	}
	charged := 0
	for _, m := range out.Matches {
		charged += searchMatchBytes(m)
	}
	if charged > searchOutputBytes {
		t.Fatal("overflowed response envelope")
	}
}

func TestSearchPureFileAndTotalByteBounds(t *testing.T) {
	for _, test := range []struct {
		size     int64
		explicit bool
		allowed  bool
		limited  bool
		code     string
	}{
		{0, true, true, false, ""}, {searchFileBytes, true, true, false, ""},
		{searchFileBytes + 1, true, false, false, "WORKSPACE_FILE_TOO_LARGE"},
		{searchFileBytes + 1, false, false, true, ""}, {-1, true, false, false, "WORKSPACE_RACE_DETECTED"},
	} {
		s := pureSearch(t, "hit")
		allowed, err := s.allowBytes(test.size, searchFileBytes, test.explicit)
		if allowed != test.allowed || s.result.ScanLimited != test.limited {
			t.Fatalf("size bound %+v", test)
		}
		if test.code != "" {
			expectCode(t, err, test.code)
		} else if err != nil {
			t.Fatal(err)
		}
	}
	s := pureSearch(t, "hit")
	s.bytes = searchTotalBytes - 1
	allowed, err := s.allowBytes(2, searchFileBytes, false)
	if err != nil || allowed || !s.stop || !s.result.ScanLimited || s.result.ResultLimited {
		t.Fatal("total byte budget")
	}
	s = pureSearch(t, "hit")
	s.bytes = searchTotalBytes
	allowed, err = s.allowBytes(0, searchFileBytes, false)
	if err != nil || !allowed || s.result.ScanLimited {
		t.Fatal("empty file charged bytes")
	}
	for _, depth := range []int{searchDepth + 1, 0} {
		s := pureSearch(t, "hit")
		if depth == 0 {
			s.directories = searchDirectories
		}
		if err := s.directory(-1, nil, nil, depth); err != nil || !s.result.ScanLimited || s.result.ResultLimited {
			t.Fatal("scan bound touched directory or lost flag")
		}
	}
	// HTML characters do not consume six bytes each in Python ensure_ascii JSON.
	ascii := searchMatchBytes(workspace.Match{
		Path: "note.md",
		Line: 1,
		Text: "abc",
	})
	if got := searchMatchBytes(workspace.Match{
		Path: "note.md",
		Line: 1,
		Text: "<>&",
	}); got != ascii {
		t.Fatal("HTML escaping altered output budget")
	}
	if got := searchMatchBytes(workspace.Match{
		Path: "note.md",
		Line: 1,
		Text: "\u2028",
	}); got-ascii != 3 {
		t.Fatal("U+2028 was charged twice")
	}
}

// A file with a second name is left out, and the result says so.
func TestSearchNativeHardLinkedFileIsAGap(t *testing.T) {
	d := fixture(t)
	put(t, d, "hard.md", []byte("hit"))
	if err := os.Link(filepath.Join(d.Root, "hard.md"), filepath.Join(d.Root, "hard2.md")); err != nil {
		t.Fatal(err)
	}
	out, err := New(d.Root+"-home").Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: ".",
		Pattern:      "hit",
	})
	if err != nil || len(out.Matches) != 0 || !out.ScanLimited {
		t.Fatalf("a file left out reads as absent: %+v %v", out, err)
	}
}
