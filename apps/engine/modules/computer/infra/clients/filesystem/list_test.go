package filesystem

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/rootfixture"
)

func TestMarkdownIsListedAndReadableAcrossRepeatedRequests(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "README.md", []byte("# Known Markdown"))
	rootfixture.Put(t, d, "TODAY.md", []byte("# Today"))
	rootfixture.Put(t, d, "plain.txt", []byte("text"))
	w := New(d.Root + "-home")
	for generation := 0; generation < 100; generation++ {
		listed, err := w.List(context.Background(), clientport.ListParams{
			Workspace:    d,
			RelativePath: ".",
		})
		if err != nil {
			t.Fatalf("generation %d: %v", generation, err)
		}
		if !reflect.DeepEqual(listed.Entries, []string{"plain.txt", "README.md", "TODAY.md"}) || listed.Truncated {
			t.Fatalf("generation %d omission: %+v", generation, listed)
		}
		for _, path := range []string{"README.md", "TODAY.md"} {
			if _, err := w.Read(context.Background(), clientport.ReadParams{
				Workspace:    d,
				RelativePath: path,
			}); err != nil {
				t.Fatalf("generation %d: %v", generation, err)
			}
		}
	}
}

func TestListOmitsDeniedLinksAndUnsupportedTypes(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "visible.md", []byte("note"))
	rootfixture.Put(t, d, "private.md", []byte("hidden"))
	rootfixture.Put(t, d, "multiply.md", []byte("hard"))
	d.DeniedPaths = []string{"private.md"}
	if err := os.Link(filepath.Join(d.Root, "multiply.md"), filepath.Join(d.Root, "second.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("visible.md", filepath.Join(d.Root, "link.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(d.Root, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(d.Root, "pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := New(d.Root+"-home").List(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Both names of the linked file; the denied one is not counted.
	if !reflect.DeepEqual(out.Entries, []string{"folder/", "visible.md"}) || out.Unshown != (folder.Unshown{
		Links:     1,
		HardLinks: 2,
		Special:   1,
	}) {
		t.Fatalf("bad filtered list %+v", out)
	}
}

func TestListHonorsCaseAndNormalizationDenials(t *testing.T) {
	for _, test := range []struct {
		name string
		deny string
	}{{".SSH", ".ssh"}, {"Café", "Café"}, {"STRASSE", "Straße"}} {
		t.Run(test.name, func(t *testing.T) {
			d := rootfixture.Descriptor(t)
			rootfixture.Put(t, d, test.name, []byte("hidden"))
			d.DeniedPaths = []string{test.deny}
			out, err := New(d.Root+"-home").List(context.Background(), clientport.ListParams{
				Workspace:    d,
				RelativePath: ".",
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Entries) != 0 {
				t.Fatal("denial alias disclosed")
			}
			_, err = New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
				Workspace:    d,
				RelativePath: test.name,
			})
			rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
		})
	}
}

func TestListBoundsAndDetectsDirectoryChange(t *testing.T) {
	d := rootfixture.Descriptor(t)
	for i := 0; i <= workspace.ListLimit; i++ {
		rootfixture.Put(t, d, fmt.Sprintf("file-%03d.md", i), []byte("note"))
	}
	out, err := New(d.Root+"-home").List(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated || len(out.Entries) != workspace.ListLimit || !workspace.Names(out.Entries) {
		t.Fatalf("not bounded %+v", out)
	}
	w := New(d.Root + "-home")
	w.afterRead = func() { rootfixture.Put(t, d, "new.md", []byte("new")) }
	out, err = w.List(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: ".",
	})
	if out != nil {
		t.Fatal("mixed listing disclosed")
	}
	rootfixture.Code(t, err, "WORKSPACE_RACE_DETECTED")
	d.ExactFilePaths = []string{"file-000.md"}
	_, err = New(d.Root+"-home").List(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: ".",
	})
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
}

func TestListUsesCasefoldSortWithoutDenialAccentFolding(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "Á.md", []byte("note"))
	rootfixture.Put(t, d, "B.md", []byte("note"))
	out, err := New(d.Root+"-home").List(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.Entries, []string{"B.md", "Á.md"}) {
		t.Fatalf("changed list ordering %+v", out)
	}
}

func TestMandatorySecretsStayHiddenWithoutOwnerExclusions(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, ".env", []byte("synthetic"))
	rootfixture.Put(t, d, "visible.md", []byte("visible"))
	if err := os.Mkdir(filepath.Join(d.Root, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	rootfixture.Put(t, d, ".ssh/key", []byte("synthetic"))
	w := New(d.Root + "-home")
	listed, err := w.List(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(listed.Entries, []string{"visible.md"}) {
		t.Fatal("mandatory secret names disclosed")
	}
	for _, name := range []string{".env", ".ssh/key", ".SSH/key"} {
		_, err := w.Read(context.Background(), clientport.ReadParams{
			Workspace:    d,
			RelativePath: name,
		})
		rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	}
	// The rule is about paths, it is not a search for secrets: an example in a
	// folder is an ordinary file.
	if err := os.Mkdir(filepath.Join(d.Root, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	rootfixture.Put(t, d, "src/.env.example", []byte("TOKEN=\n"))
	if out, err := w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "src/.env.example",
	}); err != nil || out.Text != "TOKEN=\n" {
		t.Fatal("an ordinary example refused", err)
	}
}

func TestHomeStoresCannotBeChosenAsRootsOrReachedThroughEnclosingRoots(t *testing.T) {
	d := rootfixture.Descriptor(t)
	home := filepath.Join(d.Root, "home")
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	rootfixture.Put(t, d, "home/.ssh/key", []byte("synthetic"))
	w := New(home)
	_, err := w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "home/.ssh/key",
	})
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	d.Root = filepath.Join(home, ".ssh")
	_, err = w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "key",
	})
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
}

func TestMandatoryAndOwnerPolicyBoundFailsWithoutDroppingExclusions(t *testing.T) {
	d := rootfixture.Descriptor(t)
	// Eleven mandatory paths plus 54 distinct owner paths exceed the cap.
	// Repository .npmrc follows its owner grant and is not a mandatory prefix.
	for i := 0; i < 53; i++ {
		d.DeniedPaths = append(d.DeniedPaths, fmt.Sprintf("private-%d", i))
	}
	if _, err := New(d.Root+"-home").List(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: ".",
	}); err != nil {
		t.Fatal("the largest policy refused", err)
	}
	d.DeniedPaths = append(d.DeniedPaths, "private-53")
	_, err := New(d.Root+"-home").List(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: ".",
	})
	rootfixture.Code(t, err, "WORKSPACE_POLICY_TOO_LARGE")
}

type overflowNames struct {
	remaining int
}

func (r *overflowNames) Readdirnames(count int) ([]string, error) {
	if r.remaining == 0 {
		return nil, io.EOF
	}
	if count > r.remaining {
		count = r.remaining
	}
	r.remaining -= count
	out := make([]string, count)
	for i := range out {
		out[i] = fmt.Sprintf("file-%d.md", r.remaining+i)
	}
	return out, nil
}

func TestOverflowNeverClaimsAnArbitrarySortedSubset(t *testing.T) {
	names, truncated, err := boundedNames(context.Background(), &overflowNames{remaining: 100001})
	if err != nil || !truncated || len(names) != 0 {
		t.Fatalf("partial listing disclosed %d %t %v", len(names), truncated, err)
	}
	names, truncated, err = boundedNames(context.Background(), &overflowNames{remaining: 100000})
	if err != nil || truncated || len(names) != 100000 {
		t.Fatalf("exact bound lost %d %t %v", len(names), truncated, err)
	}
}

// Real disposable native list evidence for the context operation's root proof.
func TestContextBindingComesFromCheckedRootAndSelectedDirectory(t *testing.T) {
	d := rootfixture.Descriptor(t)
	if err := os.MkdirAll(filepath.Join(d.Root, "scope", "selected"), 0700); err != nil {
		t.Fatal(err)
	}
	approved := d.ApprovedRoot
	d.Root = filepath.Join(d.Root, "scope")
	out, err := New(d.Root+"-home").List(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: "selected",
	})
	if err != nil || out == nil || out.Binding == nil {
		t.Fatalf("binding: %v", err)
	}
	if out.Binding.RelativePath != "selected" || out.Binding.Root != d.Root || out.Binding.ApprovedRoot != approved || len(out.Entries) != 0 {
		t.Fatalf("lost opened ancestor/narrowed root: %#v", out)
	}
	_, err = New(d.Root+"-home").List(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: "missing",
	})
	rootfixture.Code(t, err, "WORKSPACE_NOT_FOUND")
	if err := os.Symlink("selected", filepath.Join(d.Root, "alias")); err != nil {
		t.Fatal(err)
	}
	out, err = New(d.Root+"-home").List(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: "alias",
	})
	if out != nil {
		t.Fatal("symlink returned root proof")
	}
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
}

func TestContextBindingIsDiscardedForNativeRacesAndReplacement(t *testing.T) {
	for _, test := range []struct {
		name        string
		code        string
		relative    string
		replacement bool
	}{
		{"directory change", "WORKSPACE_RACE_DETECTED", ".", false},
		{"selected root renamed", "WORKSPACE_RACE_DETECTED", ".", true},
		{"ancestor replaced", "WORKSPACE_ROOT_CHANGED", "selected", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := rootfixture.Descriptor(t)
			if test.relative != "." {
				if err := os.Mkdir(filepath.Join(d.Root, test.relative), 0700); err != nil {
					t.Fatal(err)
				}
			}
			w := New(d.Root + "-home")
			w.afterRead = func() {
				if test.replacement {
					if err := os.Rename(d.Root, d.Root+"-old"); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { os.RemoveAll(d.Root + "-old") })
					if err := os.Mkdir(d.Root, 0700); err != nil {
						t.Fatal(err)
					}
				} else {
					rootfixture.Put(t, d, "new.md", []byte("change"))
				}
			}
			out, err := w.List(context.Background(), clientport.ListParams{
				Workspace:    d,
				RelativePath: test.relative,
			})
			if out != nil {
				t.Fatal("stale native root proof disclosed")
			}
			rootfixture.Code(t, err, test.code)
		})
	}
}
