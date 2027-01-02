//go:build darwin || linux

package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestRepositoryConfigNativeOrdinaryReadCreateEdit(t *testing.T) {
	d, home, repo := repositoryConfigNativeFixture(t)
	d.Root = repo // Keep the independently measured approved ancestor.
	w, m := New(home), newMutable(t, home)
	for _, path := range []string{".npmrc", "nested/.NPMRC"} {
		before := "repository-marker=before\n"
		receipt, err := m.Mutate(context.Background(), repositoryConfigNativeMutation(d, mutation.Write{
			RelativePath: path,
			Content:      before,
		}))
		if err != nil || receipt == nil {
			t.Fatal("repository config creation refused", err)
		}
		read, err := w.Read(context.Background(), clientport.ReadRequest{
			Workspace:    d,
			RelativePath: path,
		})
		if err != nil || read.Text != before {
			t.Fatal("repository read failed", err)
		}
		listed, err := w.List(context.Background(), clientport.ListRequest{
			Workspace:    d,
			RelativePath: filepath.Dir(path),
		})
		if err != nil || !slices.Contains(listed.Entries, filepath.Base(path)) {
			t.Fatal("repository config not listed", err)
		}
		searched, err := w.Search(context.Background(), clientport.SearchRequest{
			Workspace:    d,
			RelativePath: path,
			Pattern:      "repository-marker",
		})
		if err != nil || len(searched.Matches) != 1 || searched.Matches[0].Path != path {
			t.Fatal("repository config not searched", err)
		}
		receipt, err = m.Mutate(context.Background(), repositoryConfigNativeMutation(d, mutation.Edit{
			RelativePath:   path,
			ExpectedSHA256: read.SHA256,
			Edits: []mutation.TextEdit{{
				OldText: "before",
				NewText: "after",
			}},
		}))
		if err != nil || receipt == nil {
			t.Fatal("repository config edit refused", err)
		}
		read, err = w.Read(context.Background(), clientport.ReadRequest{
			Workspace:    d,
			RelativePath: path,
		})
		if err != nil || read.Text != "repository-marker=after\n" {
			t.Fatal("repository config edit not retained", err)
		}
	}
}

// The digest of a read is the one an edit is guarded by: it covers the mark and
// every line ending, and an edit of changed bytes is a conflict.
func TestReadDigestGuardsAnEditNative(t *testing.T) {
	d := fixture(t)
	put(t, d, "note.md", []byte("\ufeffbefore\r\nkeep\n"))
	w, m := New(d.Root+"-home"), newMutable(t, d.Root+"-home")
	read, err := w.Read(context.Background(), clientport.ReadRequest{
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
			expectCode(t, err, "WORKSPACE_MUTATION_CONFLICT")
		}
		if raw, err := os.ReadFile(filepath.Join(d.Root, "note.md")); err != nil || string(raw) != "\ufeffafter\r\nkeep\n" {
			t.Fatalf("%q %v", raw, err)
		}
	}
}

// The stores of the agents follow the owner's approval, below the home folder
// and as roots of their own. The home is synthetic.
func TestAgentStoresNativeReadListSearchCreateEdit(t *testing.T) {
	for _, name := range []string{".codex", ".claude"} {
		for _, direct := range []bool{false, true} {
			t.Run(name+"/"+strconv.FormatBool(direct), func(t *testing.T) {
				d := fixture(t)
				w, m := New(d.Root), newMutable(t, d.Root)
				if err := os.Mkdir(filepath.Join(d.Root, name), 0700); err != nil {
					t.Fatal(err)
				}
				put(t, d, name+"/marker.txt", []byte("marker before\n"))
				folder, prefix := name, name+"/"
				if direct {
					d.Root = filepath.Join(d.Root, name)
					folder, prefix = ".", ""
				}
				path := prefix + "marker.txt"
				read, err := w.Read(context.Background(), clientport.ReadRequest{
					Workspace:    d,
					RelativePath: path,
				})
				if err != nil || read.Text != "marker before\n" {
					t.Fatal("read", err)
				}
				listed, err := w.List(context.Background(), clientport.ListRequest{
					Workspace:    d,
					RelativePath: folder,
				})
				if err != nil || !slices.Equal(listed.Entries, []string{"marker.txt"}) {
					t.Fatal("list", listed, err)
				}
				found, err := w.Search(context.Background(), clientport.SearchRequest{
					Workspace:    d,
					RelativePath: ".",
					Pattern:      "marker",
				})
				if err != nil || len(found.Matches) != 1 || found.Matches[0].Path != path {
					t.Fatal("search", found, err)
				}
				edit := mutation.Edit{
					RelativePath:   path,
					ExpectedSHA256: read.SHA256,
					Edits: []mutation.TextEdit{{
						OldText: "before",
						NewText: "after",
					}},
				}
				for _, op := range []mutation.Operation{mutation.Write{RelativePath: prefix + "new.txt", Content: "new"}, edit} {
					if _, err := m.Mutate(context.Background(), repositoryConfigNativeMutation(d, op)); err != nil {
						t.Fatal(op.Kind(), err)
					}
				}
				d.DeniedPaths = []string{path}
				if _, err = w.Read(context.Background(), clientport.ReadRequest{
					Workspace:    d,
					RelativePath: path,
				}); err == nil {
					t.Fatal("an excluded file was read")
				}
				edit.ExpectedSHA256 = digest.Of([]byte("marker after\n"))
				_, err = m.Mutate(context.Background(), repositoryConfigNativeMutation(d, edit))
				expectCode(t, err, "WORKSPACE_PATH_REFUSED")
			})
		}
	}
}

// Disposable physical filesystem only: no live profile, journal or MCP.
func TestNativeRemoveOneFilePreservesNeighbor(t *testing.T) {
	d := fixture(t)
	put(t, d, "owned.md", []byte("owned"))
	put(t, d, "neighbor.md", []byte("keep"))
	op := mutation.Remove{
		RelativePath:   "owned.md",
		ExpectedSHA256: digest.Of([]byte("owned")),
	}
	request := clientport.MutationRequest{
		Workspace: clientport.MutationDescriptor{
			WorkspaceID:  d.WorkspaceID,
			Root:         d.Root,
			ApprovedRoot: d.ApprovedRoot,
		},
		Operation:       op,
		BeforePublish:   func(context.Context) error { return nil },
		WithPublication: func(_ context.Context, publish func() error) error { return publish() },
	}
	out, err := newMutable(t, d.Root+"-home").Mutate(context.Background(), request)
	if err != nil || out == nil || out.BeforeSHA256 == nil || *out.BeforeSHA256 != op.ExpectedSHA256 || out.AfterSHA256 != "" {
		t.Fatalf("bad removal: %+v %v", out, err)
	}
	if _, err := os.Lstat(filepath.Join(d.Root, "owned.md")); !os.IsNotExist(err) {
		t.Fatalf("target remains: %v", err)
	}
	neighbor, err := os.ReadFile(filepath.Join(d.Root, "neighbor.md"))
	if err != nil || string(neighbor) != "keep" {
		t.Fatal("neighbor changed")
	}
	entries, err := os.ReadDir(d.Root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "neighbor.md" {
		t.Fatalf("successful removal retained a stage: %v %v", entries, err)
	}
}

type nativeMoveRace struct {
	mutationFS
	before func() error
}

func (f nativeMoveRace) moveExclusive(from int, name string, to int, target string) error {
	if err := f.before(); err != nil {
		return err
	}
	return f.mutationFS.moveExclusive(from, name, to, target)
}

// The external replacement is injected immediately before the real
// rename. This is a disposable race witness, not adversarial same-UID isolation.
func TestNativeRemoveRetainsReplacementAtMoveBoundary(t *testing.T) {
	d := fixture(t)
	put(t, d, "owned.md", []byte("owned"))
	put(t, d, "replacement.tmp", []byte("replacement"))
	op := mutation.Remove{
		RelativePath:   "owned.md",
		ExpectedSHA256: digest.Of([]byte("owned")),
	}
	request := clientport.MutationRequest{
		Workspace: clientport.MutationDescriptor{
			WorkspaceID:  d.WorkspaceID,
			Root:         d.Root,
			ApprovedRoot: d.ApprovedRoot,
		},
		Operation:       op,
		BeforePublish:   func(context.Context) error { return nil },
		WithPublication: func(_ context.Context, publish func() error) error { return publish() },
	}
	m := newMutable(t, d.Root+"-home")
	m.fs = nativeMoveRace{
		mutationFS: m.fs,
		before: func() error {
			return os.Rename(filepath.Join(d.Root, "replacement.tmp"), filepath.Join(d.Root, "owned.md"))
		},
	}
	out, err := m.Mutate(context.Background(), request)
	nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if out != nil {
		t.Fatal("replacement must not produce a success receipt")
	}
	entries, err := os.ReadDir(d.Root)
	if err != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), ".farol-mutation-") {
		t.Fatalf("expected retained stage: %v %v", entries, err)
	}
	data, err := os.ReadFile(filepath.Join(d.Root, entries[0].Name(), "candidate"))
	if err != nil || string(data) != "replacement" {
		t.Fatalf("replacement was not retained: %q %v", data, err)
	}
}
