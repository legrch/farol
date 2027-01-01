//go:build darwin || linux

package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestGitMetadataRechecksHeldDescriptorsAndBytes(t *testing.T) {
	cases := map[string]func(*testing.T, fixture){
		"root-renamed": func(t *testing.T, f fixture) {
			if err := os.Rename(f.root.Path, f.root.Path+"-moved"); err != nil {
				t.Fatal(err)
			}
		},
		"root-replaced": func(t *testing.T, f fixture) {
			if err := os.Rename(f.root.Path, f.root.Path+"-moved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(f.root.Path, 0700); err != nil {
				t.Fatal(err)
			}
		},
		"common-renamed": func(t *testing.T, f fixture) {
			if err := os.Rename(f.common, f.common+"-moved"); err != nil {
				t.Fatal(err)
			}
		},
		"metadata-replaced": func(t *testing.T, f fixture) {
			if err := os.Rename(f.dot, f.dot+"-moved"); err != nil {
				t.Fatal(err)
			}
			writeMetadata(t, f.dot, "gitdir: "+f.admin+"\n")
		},
		"metadata-rewritten": func(t *testing.T, f fixture) {
			writeMetadata(t, filepath.Join(f.admin, "commondir"), "../../other\n")
		},
		"common-redirect-introduced": func(t *testing.T, f fixture) {
			writeMetadata(t, filepath.Join(f.common, "commondir"), "..\n")
		},
		"hardlink-introduced": func(t *testing.T, f fixture) {
			if err := os.Link(f.dot, f.dot+"-late-link"); err != nil {
				t.Fatal(err)
			}
		},
		"same-size-restored-mtime": func(t *testing.T, f fixture) {
			p := filepath.Join(f.admin, "HEAD")
			st, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			writeMetadata(t, p, "ref: refs/heads/change\n")
			if err := os.Chtimes(p, st.ModTime(), st.ModTime()); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, true)
			r := newReader(context.Background())
			defer r.close()
			if _, err := r.resolve(f.root); err != nil {
				t.Fatal(err)
			}
			mutate(t, f)
			if err := r.verify(); !errors.Is(err, domain.ErrIdentity) {
				t.Fatalf("changed metadata accepted: %v", err)
			}
		})
	}
}

func TestGitMetadataClosesOwnedDescriptors(t *testing.T) {
	f := newFixture(t, true)
	r := newReader(context.Background())
	if _, err := r.resolve(f.root); err != nil {
		r.close()
		t.Fatal(err)
	}
	files := make([]*os.File, 0, len(r.held))
	for _, held := range r.held {
		files = append(files, held.file)
	}
	r.close()
	for _, file := range files {
		if _, err := file.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("descriptor still open: %v", err)
		}
	}
	if err := r.verify(); !errors.Is(err, domain.ErrIdentity) {
		t.Fatalf("closed reader accepted: %v", err)
	}
}

func TestGitMetadataDoesNotBindUnrelatedDirectoryEntries(t *testing.T) {
	f := newFixture(t, true)
	r := newReader(context.Background())
	defer r.close()
	if _, err := r.resolve(f.root); err != nil {
		t.Fatal(err)
	}
	// A sibling affects parent times/link count, not any selected path or file.
	if err := os.Mkdir(filepath.Join(filepath.Dir(f.root.Path), "unrelated"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := r.verify(); err != nil {
		t.Fatalf("unrelated entry changed selection: %v", err)
	}
}
