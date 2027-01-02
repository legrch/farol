//go:build darwin || linux

package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/tests/support/rootfixture"
)

// The digest of a read is the one an edit is guarded by: it covers the mark and
// every line ending, and an edit of changed bytes is a conflict.
func TestReadDigestGuardsAnEditNative(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "note.md", []byte("\ufeffbefore\r\nkeep\n"))
	w, m := New(d.Root+"-home"), newMutable(t, d.Root+"-home")
	read, err := w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "note.md",
	})
	if err != nil {
		t.Fatal(err)
	}
	edit := repositoryConfigNativeMutation(d, mutation.Edit{
		RelativePath:   "note.md",
		ExpectedSHA256: read.SHA256,
		Edits: []mutation.TextEdit{{
			OldText: "before",
			NewText: "after",
		}},
	})
	for _, first := range []bool{true, false} {
		receipt, err := m.Mutate(context.Background(), edit)
		if first && (err != nil || *receipt.BeforeSHA256 != read.SHA256) {
			t.Fatal("edit refused", err)
		}
		if !first {
			rootfixture.Code(t, err, "WORKSPACE_MUTATION_CONFLICT")
		}
		if raw, err := os.ReadFile(filepath.Join(d.Root, "note.md")); err != nil || string(raw) != "\ufeffafter\r\nkeep\n" {
			t.Fatalf("%q %v", raw, err)
		}
	}
}
