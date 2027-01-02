package scan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
	"github.com/legrch/farol/tests/support/rootfixture"
)

func TestSearchPureLinesUTF8AndExcerpt(t *testing.T) {
	s := pureSearch(t, "hit")
	text := "first\r\nhit\v🌊\u2028same\r\n" + strings.Repeat("🌊", 700) + "hit" + strings.Repeat("Ж", 50) + "\n"
	if err := s.lines("Note with spaces 🌊.md", []byte(text)); err != nil {
		t.Fatal(err)
	}
	if len(s.Result.Matches) != 2 || s.Result.Matches[0].Line != 2 || s.Result.Matches[0].Text != "hit�🌊\u2028same" || s.Result.Matches[0].Truncated || s.Result.Matches[1].Line != 3 || !s.Result.Matches[1].Truncated || len([]rune(s.Result.Matches[1].Text)) != 500 || !strings.Contains(s.Result.Matches[1].Text, "hit") {
		t.Fatalf("line/excerpt %+v", s.Result)
	}
	s = pureSearch(t, "^")
	if err := s.lines("empty.md", nil); err != nil || len(s.Result.Matches) != 0 {
		t.Fatal("empty input had a line")
	}
	if err := s.lines("lines.md", []byte("\n\n")); err != nil || len(s.Result.Matches) != 2 {
		t.Fatal("phantom final LF hit or lost empty lines")
	}
	s = pureSearch(t, "hit")
	s.lines("long.md", []byte(strings.Repeat("a", 600)+"hit"+strings.Repeat("b", 100)))
	if !strings.Contains(s.Result.Matches[0].Text, "hit") {
		t.Fatal("long line hid match")
	}
}

func TestSearchPureLimitsAreIndependent(t *testing.T) {
	for _, n := range []int{100, 101} {
		s := pureSearch(t, "hit")
		s.lines("note.md", []byte(strings.Repeat("hit\n", n)))
		if len(s.Result.Matches) != 100 || s.Result.ResultLimited != (n > 100) || s.Result.ScanLimited {
			t.Fatalf("result limit n=%d %+v", n, s.Result)
		}
	}
	s := pureSearch(t, "hit")
	s.output = searchOutputBytes - 1
	s.lines("note.md", []byte("hit"))
	if !s.Result.ResultLimited || s.Result.ScanLimited || len(s.Result.Matches) != 0 {
		t.Fatal("lost serialized-byte ceiling")
	}
	s = pureSearch(t, "hit")
	s.lines("first.md", []byte("hit"))
	s.Deadline = time.Now().Add(-time.Second)
	if err := s.lines("note.md", []byte("hit")); err != nil || len(s.Result.Matches) != 1 || !s.Result.ScanLimited || s.Result.ResultLimited || !s.stop {
		t.Fatalf("deadline lost what was found or became absence: %+v %v", s.Result, err)
	}
	s = pureSearch(t, "hit")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.Ctx = ctx
	rootfixture.Code(t, s.lines("note.md", []byte("hit")), "WORKSPACE_REQUEST_CANCELLED")
}

func TestSearchNativeOutputByteBudget(t *testing.T) {
	d := rootfixture.Descriptor(t)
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
	p, err := policy.Parse(d.Root+"-home", "", d)
	if err != nil {
		t.Fatal(err)
	}
	root, _, err := walk.OpenedRoot(d)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(root)
	s := pureSearch(t, "hit")
	s.Root, s.Policy = root, p
	err = s.Directory(root, nil, nil, 0)
	out := s.Result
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
		if allowed != test.allowed || s.Result.ScanLimited != test.limited {
			t.Fatalf("size bound %+v", test)
		}
		if test.code != "" {
			rootfixture.Code(t, err, test.code)
		} else if err != nil {
			t.Fatal(err)
		}
	}
	s := pureSearch(t, "hit")
	s.bytes = searchTotalBytes - 1
	allowed, err := s.allowBytes(2, searchFileBytes, false)
	if err != nil || allowed || !s.stop || !s.Result.ScanLimited || s.Result.ResultLimited {
		t.Fatal("total byte budget")
	}
	s = pureSearch(t, "hit")
	s.bytes = searchTotalBytes
	allowed, err = s.allowBytes(0, searchFileBytes, false)
	if err != nil || !allowed || s.Result.ScanLimited {
		t.Fatal("empty file charged bytes")
	}
	for _, depth := range []int{searchDepth + 1, 0} {
		s := pureSearch(t, "hit")
		if depth == 0 {
			s.directories = searchDirectories
		}
		if err := s.Directory(-1, nil, nil, depth); err != nil || !s.Result.ScanLimited || s.Result.ResultLimited {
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
