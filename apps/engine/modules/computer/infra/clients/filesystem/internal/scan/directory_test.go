package scan

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
	"github.com/legrch/farol/tests/support/rootfixture"
)

type searchPureNames struct {
	names []string
}

func (n *searchPureNames) Readdirnames(count int) ([]string, error) {
	if len(n.names) == 0 {
		return nil, io.EOF
	}
	take := min(count, len(n.names))
	out := n.names[:take]
	n.names = n.names[take:]
	return out, nil
}

func TestSearchPureGlobalEntryBudget(t *testing.T) {
	s := pureSearch(t, "hit")
	s.entries = searchEntries - 2
	names, limited, err := s.names(&searchPureNames{names: []string{"b", "a"}})
	if err != nil || limited || len(names) != 2 || s.entries != searchEntries {
		t.Fatal("exact entry bound")
	}
	s = pureSearch(t, "hit")
	s.entries = searchEntries - 2
	names, limited, err = s.names(&searchPureNames{names: []string{"a", "b", "c"}})
	if err != nil || !limited || len(names) != 0 || s.entries != searchEntries {
		t.Fatal("overflow disclosed arbitrary subset")
	}
}

// A walk that reaches its deadline keeps what it has proven.
func TestSearchNativeDeadlineKeepsProvenMatches(t *testing.T) {
	d := rootfixture.Descriptor(t)
	if err := os.Mkdir(filepath.Join(d.Root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.md", "sub/b.md", "z.md"} {
		rootfixture.Put(t, d, name, []byte("hit"))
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
	reads := 0
	s.AfterRead = func() {
		if reads++; reads == 2 {
			s.Deadline = time.Now().Add(-time.Second)
		}
	}
	if err := s.Directory(root, nil, nil, 0); err != nil || found(s.Result) != "a.md" || !s.Result.ScanLimited || s.Result.ResultLimited {
		t.Fatalf("deadline: %+v %v", s.Result, err)
	}
}

// found is the paths of the matches, in order.
func found(out *clientport.SearchResult) string {
	var paths []string
	for _, match := range out.Matches {
		paths = append(paths, match.Path)
	}
	return strings.Join(paths, ",")
}
