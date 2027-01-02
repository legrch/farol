package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/rootfixture"
)

// Native tests require a separate Lead grant. Pure runs use an anchored name
// selection excluding every TestRepositoryConfigNative case. Fixtures use a
// synthetic HOME under a disposable approved root, never owner HOME or profiles.
func repositoryConfigNativeFixture(t *testing.T) (clientport.Descriptor, string, string) {
	t.Helper()
	d := rootfixture.Descriptor(t)
	home := filepath.Join(d.Root, "home")
	repo := filepath.Join(home, "code", "repo")
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	return d, home, repo
}

func repositoryConfigNativeMutation(d clientport.Descriptor, op mutation.Operation) clientport.MutateParams {
	return clientport.MutateParams{
		Workspace: clientport.MutationDescriptor{
			WorkspaceID:  d.WorkspaceID,
			Root:         d.Root,
			ApprovedRoot: d.ApprovedRoot,
			DeniedPaths:  d.DeniedPaths,
		},
		Operation:       op,
		BeforePublish:   func(context.Context) error { return nil },
		WithPublication: func(_ context.Context, publish func() error) error { return publish() },
	} // Synthetic lease double, not admission proof.
}

func repositoryConfigNativeRefused(t *testing.T, home string, d clientport.Descriptor, path string) {
	t.Helper()
	w, m := New(home), newMutable(t, home)
	read, err := w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: path,
	})
	if read != nil {
		t.Fatal("refused config disclosed response")
	}
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	for _, op := range []mutation.Operation{
		mutation.Write{RelativePath: path, Content: "blocked"},
		mutation.Edit{
			RelativePath:   path,
			ExpectedSHA256: digest.Of([]byte("synthetic-marker\n")),
			Edits: []mutation.TextEdit{{
				OldText: "synthetic",
				NewText: "blocked",
			}},
		},
	} {
		receipt, err := m.Mutate(context.Background(), repositoryConfigNativeMutation(d, op))
		if receipt != nil {
			t.Fatal("refused config returned mutation receipt")
		}
		rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	}
}

func TestRepositoryConfigNativeHomeExclusionsAndAliases(t *testing.T) {
	d, home, repo := repositoryConfigNativeFixture(t)
	rootfixture.Put(t, d, "home/.npmrc", []byte("synthetic-marker\n"))
	rootfixture.Put(t, d, "home/code/repo/.npmrc", []byte("synthetic-marker\n"))
	for _, selected := range []struct {
		root string
		path string
	}{{d.Root, "home/.NPMRC"}, {home, ".npmrc"}, {repo, ".npmrc"}} {
		target := d
		target.Root = selected.root
		if selected.root == repo {
			target.DeniedPaths = []string{".NPMRC"}
		}
		repositoryConfigNativeRefused(t, home, target, selected.path)
		searched, err := New(home).Search(context.Background(), clientport.SearchParams{
			Workspace:    target,
			RelativePath: selected.path,
			Pattern:      "synthetic-marker",
		})
		if searched != nil {
			t.Fatal("refused config search disclosed response")
		}
		rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
		listed, err := New(home).List(context.Background(), clientport.ListParams{
			Workspace:    target,
			RelativePath: ".",
		})
		if err != nil || slices.Contains(listed.Entries, ".npmrc") {
			t.Fatal("protected/excluded file listed", err)
		}
	}
	target := d
	target.Root = filepath.Join(home, ".npmrc")
	_, err := New(home).List(context.Background(), clientport.ListParams{
		Workspace:    target,
		RelativePath: ".",
	})
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	if err := os.Remove(target.Root); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".NPMRC", "child", "repo"), 0700); err != nil {
		t.Fatal(err)
	}
	target.Root = filepath.Join(home, ".NPMRC", "child", "repo")
	repositoryConfigNativeRefused(t, home, target, "config.txt")
}

func TestRepositoryConfigNativeLinksAndRootReplacement(t *testing.T) {
	d, home, repo := repositoryConfigNativeFixture(t)
	rootfixture.Put(t, d, "home/.npmrc", []byte("synthetic-marker\n"))
	if err := os.Symlink(filepath.Join(home, ".npmrc"), filepath.Join(repo, ".npmrc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(home, ".npmrc"), filepath.Join(repo, "hard.npmrc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, filepath.Join(repo, "alias")); err != nil {
		t.Fatal(err)
	}
	d.Root = repo
	for _, path := range []string{".npmrc", "hard.npmrc", "alias/.npmrc"} {
		repositoryConfigNativeRefused(t, home, d, path)
	}
	// Bind to the repo itself before replacing that approved object.
	d.ApprovedRoot = workspace.Root{Path: repo}
	var info unix.Stat_t
	if err := unix.Lstat(repo, &info); err != nil {
		t.Fatal(err)
	}
	d.ApprovedRoot.Device, d.ApprovedRoot.Inode = strconv.FormatUint(uint64(info.Dev), 10), strconv.FormatUint(uint64(info.Ino), 10)
	if err := os.Rename(repo, repo+"-retained"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	// The replacement directory at the approved path is the workspace now;
	// it has no .npmrc, and the retained original is never reached.
	_, err := New(home).Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: ".npmrc",
	})
	rootfixture.Code(t, err, "WORKSPACE_NOT_FOUND")
}

// Reads/lists use real disposable filesystem descriptors. Mutation cases use the
// existing explicitly labelled syscall model: they are not native-write evidence.
func TestRootFilePolicyReadsAndListsApprovedNames(t *testing.T) {
	d := rootfixture.Descriptor(t)
	d.FilePolicy = authority.RootScopedFiles
	w, err := NewWithFilePolicy(d.Root, authority.RootScopedFiles)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".env", ".npmrc", ".git-credentials", ".netrc"} {
		rootfixture.Put(t, d, name, []byte("SYNTHETIC_OWNER_APPROVED\n"))
		got, err := w.Read(context.Background(), clientport.ReadParams{
			Workspace:    d,
			RelativePath: name,
		})
		if err != nil || got.Text != "SYNTHETIC_OWNER_APPROVED\n" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	listed, err := w.List(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: ".",
	})
	if err != nil || listed.Truncated {
		t.Fatal(err)
	}
	for _, name := range []string{".env", ".npmrc", ".git-credentials", ".netrc"} {
		if !slices.Contains(listed.Entries, name) {
			t.Fatalf("approved name hidden: %s", name)
		}
	}
	for _, dir := range []string{".ssh", ".git", ".codex", ".claude"} {
		if err := os.Mkdir(filepath.Join(d.Root, dir), 0700); err != nil {
			t.Fatal(err)
		}
		rootfixture.Put(t, d, dir+"/fixture", []byte("SYNTHETIC\n"))
		if _, err := w.Read(context.Background(), clientport.ReadParams{
			Workspace:    d,
			RelativePath: dir + "/fixture",
		}); err != nil {
			t.Fatal(dir, err)
		}
	}
	// Existing persisted callers do not silently acquire the new semantics.
	legacy := d
	legacy.FilePolicy = authority.LegacyProtectedFiles
	_, err = New(d.Root).Read(context.Background(), clientport.ReadParams{
		Workspace:    legacy,
		RelativePath: ".env",
	})
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
}

func TestRootFilePolicyStillEnforcesExplicitScopeAndPhysicalBoundary(t *testing.T) {
	d := rootfixture.Descriptor(t)
	d.FilePolicy = authority.RootScopedFiles
	w, err := NewWithFilePolicy(d.Root, authority.RootScopedFiles)
	if err != nil {
		t.Fatal(err)
	}
	rootfixture.Put(t, d, ".env", []byte("SYNTHETIC\n"))
	d.DeniedPaths = []string{".env"}
	_, err = w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: ".env",
	})
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	d.DeniedPaths = nil
	d.ExactFilePaths = []string{"other"}
	if _, err = w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: ".env",
	}); err == nil {
		t.Fatal("exact-file scope widened")
	}
	d.ExactFilePaths = nil
	for _, name := range []string{"../outside", "/outside", "nested/../.env"} {
		if _, err = w.Read(context.Background(), clientport.ReadParams{
			Workspace:    d,
			RelativePath: name,
		}); err == nil {
			t.Fatalf("invalid path accepted: %s", name)
		}
	}
	if err := os.Symlink(".env", filepath.Join(d.Root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "link",
	}); err == nil {
		t.Fatal("unsandboxed File API followed a link")
	}
	// A stale saved pair is diagnostic only; links stay refused above.
	d.ApprovedRoot.Inode = "0"
	if _, err = w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: ".env",
	}); err != nil {
		t.Fatalf("stale saved identity refused: %v", err)
	}
}

func TestRootFilePolicyRejectsUnknownSelection(t *testing.T) {
	if _, err := NewWithFilePolicy("/home/test", "full-access-typo"); err == nil {
		t.Fatal("unknown policy accepted")
	}
	if _, err := NewMutableWithFilePolicy("/home/test", "full-access-typo"); err == nil {
		t.Fatal("unknown mutable policy accepted")
	}
	if _, err := NewWithFilePolicy("../home", authority.RootScopedFiles); err == nil {
		t.Fatal("invalid host accepted")
	}
}
