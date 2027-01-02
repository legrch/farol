package filesystem

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Real disposable native list evidence for the context operation's root proof.
func TestContextBindingComesFromCheckedRootAndSelectedDirectory(t *testing.T) {
	d := fixture(t)
	if err := os.MkdirAll(filepath.Join(d.Root, "scope", "selected"), 0700); err != nil {
		t.Fatal(err)
	}
	approved := d.ApprovedRoot
	d.Root = filepath.Join(d.Root, "scope")
	out, err := New(d.Root+"-home").List(context.Background(), clientport.ListRequest{
		Workspace:    d,
		RelativePath: "selected",
	})
	if err != nil || out == nil || out.Binding == nil {
		t.Fatalf("binding: %v", err)
	}
	if out.Binding.RelativePath != "selected" || out.Binding.Root != d.Root || out.Binding.ApprovedRoot != approved || len(out.Entries) != 0 {
		t.Fatalf("lost opened ancestor/narrowed root: %#v", out)
	}
	_, err = New(d.Root+"-home").List(context.Background(), clientport.ListRequest{
		Workspace:    d,
		RelativePath: "missing",
	})
	expectCode(t, err, "WORKSPACE_NOT_FOUND")
	if err := os.Symlink("selected", filepath.Join(d.Root, "alias")); err != nil {
		t.Fatal(err)
	}
	out, err = New(d.Root+"-home").List(context.Background(), clientport.ListRequest{
		Workspace:    d,
		RelativePath: "alias",
	})
	if out != nil {
		t.Fatal("symlink returned root proof")
	}
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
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
			d := fixture(t)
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
					put(t, d, "new.md", []byte("change"))
				}
			}
			out, err := w.List(context.Background(), clientport.ListRequest{
				Workspace:    d,
				RelativePath: test.relative,
			})
			if out != nil {
				t.Fatal("stale native root proof disclosed")
			}
			expectCode(t, err, test.code)
		})
	}
}

// Policy-only synthetic paths: these tests never open agent stores. Physical
// identity, no-follow, authority and mutation checks retain their own suites.
func TestAgentStoresFollowDescriptorPolicy(t *testing.T) {
	const home = "/Users/example"
	for _, store := range []string{".codex", ".claude", ".Codex", ".CLAUDE"} {
		t.Run(store, func(t *testing.T) {
			for _, root := range []string{home, "/Users", home + "/" + store, home + "/" + store + "/worktrees/task/repo"} {
				p, err := New(home).parsePolicy(clientport.Descriptor{Root: root})
				if err != nil {
					t.Fatalf("approved root %s refused: %v", root, err)
				}
				relative := "config.toml"
				if root == home {
					relative = store + "/config.toml"
				}
				if root == "/Users" {
					relative = "example/" + store + "/config.toml"
				}
				if p.denies(strings.Split(relative, "/")) || !p.permitsFile(relative) {
					t.Fatalf("agent store unexpectedly denied at %s", root)
				}
			}
		})
	}
}

func TestAgentStoreExplicitExclusionsAndExactFileScopesRemain(t *testing.T) {
	const home = "/Users/example"
	for _, store := range []string{".codex", ".claude"} {
		t.Run(store, func(t *testing.T) {
			d := clientport.Descriptor{
				Root:        home,
				DeniedPaths: []string{store},
			}
			p, err := New(home).parsePolicy(d)
			if err != nil {
				t.Fatal(err)
			}
			if !p.denies([]string{strings.ToUpper(store), "session.jsonl"}) {
				t.Fatal("explicit normalized exclusion lost")
			}
			d = clientport.Descriptor{
				Root:           home + "/" + store,
				DeniedPaths:    []string{"private"},
				ExactFilePaths: []string{"selected.txt"},
			}
			p, err = New(home).parsePolicy(d)
			if err != nil {
				t.Fatal(err)
			}
			if !p.denies([]string{"private", "value"}) || !p.permitsFile("selected.txt") || p.permitsFile("other.txt") {
				t.Fatal("descriptor scope widened")
			}
			d.ExactFilePaths = []string{}
			p, err = New(home).parsePolicy(d)
			if err != nil || p.permitsFile("selected.txt") {
				t.Fatal("empty exact-file grant widened", err)
			}
		})
	}
}

func TestAgentStoreChangePreservesOtherMandatoryStores(t *testing.T) {
	const home = "/Users/example"
	w := New(home)
	p, err := w.parsePolicy(clientport.Descriptor{Root: home})
	if err != nil {
		t.Fatal(err)
	}
	for _, store := range []string{".ssh", ".AWS", ".gnupg", "Library/Keychains"} {
		if !p.denies(strings.Split(store+"/value", "/")) {
			t.Fatal("mandatory denial lost", store)
		}
		_, err := w.parsePolicy(clientport.Descriptor{Root: home + "/" + store + "/.codex"})
		expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	}
}

// Pure synthetic path policy only. Native filesystem cases have separate names.
func TestRepositoryConfigPureOrdinaryRoots(t *testing.T) {
	const home = "/Users/example"
	w := New(home)
	for _, root := range []string{"/repo", home + "/code/repo", home + "/code/repo/.NPMRC", home + "/code/repo/.npmrc/child", home + "grown"} {
		p, err := w.parsePolicy(clientport.Descriptor{Root: root})
		if err != nil {
			t.Fatal(root, err)
		}
		var denied []string
		for _, parts := range p.denied {
			denied = append(denied, strings.Join(parts, "/"))
		}
		want := ".env,.ssh,.aws,.gnupg,.git,.git-credentials,.netrc,.pypirc,.docker/config.json,.kube/config,Library/Keychains"
		if strings.Join(denied, ",") != want {
			t.Fatal("root mandatory list changed beyond .npmrc", denied)
		}
		for _, relative := range []string{".npmrc", ".NPMRC", "nested/.npmrc"} {
			if p.denies(strings.Split(relative, "/")) || !p.permitsFile(relative) {
				t.Fatal("ordinary repository config denied", root, relative)
			}
		}
	}
}

func TestRepositoryConfigPureHomeAndExclusions(t *testing.T) {
	const home = "/Users/example"
	w := New(home)
	for _, root := range []string{home, "/Users", "/USERS/EXAMPLE"} {
		p, err := w.parsePolicy(clientport.Descriptor{Root: root})
		if err != nil {
			t.Fatal(err)
		}
		prefix := ""
		if root == "/Users" {
			prefix = "EXAMPLE/"
		}
		if !p.denies(strings.Split(prefix+".NPMRC", "/")) || p.denies(strings.Split(prefix+"code/repo/.npmrc", "/")) {
			t.Fatal("HOME-only denial misplaced", root)
		}
	}
	for _, root := range []string{home + "/.npmrc", "/USERS/EXAMPLE/.NPMRC", home + "/.NPMRC/child/repo"} {
		_, err := w.parsePolicy(clientport.Descriptor{Root: root})
		expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	}
	for _, exclusion := range []string{".npmrc", "nested/.NPMRC", "nested"} {
		p, err := w.parsePolicy(clientport.Descriptor{
			Root:           "/repo",
			DeniedPaths:    []string{exclusion},
			ExactFilePaths: []string{exclusion},
		})
		if err != nil || !p.denies(strings.Split(strings.ToUpper(exclusion), "/")) {
			t.Fatal("exact-file scope bypassed exclusion", exclusion, err)
		}
	}
}

func TestRepositoryConfigPureMutationPolicy(t *testing.T) {
	m := &Mutable{home: "/Users/example"} // No syscall adapter selected.
	d := clientport.MutationDescriptor{Root: "/Users/example/code/repo"}
	for _, path := range []string{".npmrc", "nested/.NPMRC"} {
		if err := m.policy(d, path); err != nil {
			t.Fatal("repository mutation blanket-denied", err)
		}
		for _, writeOnly := range []bool{false, true} {
			excluded := d
			if writeOnly {
				excluded.WriteDeniedPaths = []string{strings.ToUpper(path)}
			} else {
				excluded.DeniedPaths = []string{strings.ToUpper(path)}
			}
			expectCode(t, m.policy(excluded, path), "WORKSPACE_PATH_REFUSED")
		}
	}
	d.Root = "/Users/example"
	expectCode(t, m.policy(d, ".NPMRC"), "WORKSPACE_PATH_REFUSED")
	d.Root = "/Users"
	expectCode(t, m.policy(d, "EXAMPLE/.npmrc"), "WORKSPACE_PATH_REFUSED")
	for _, path := range []string{".git/config", "nested/.GIT/config", ".ssh/config"} {
		d.Root = "/repo"
		expectCode(t, m.policy(d, path), "WORKSPACE_PATH_REFUSED")
	}
}

// Native tests require a separate Lead grant. Pure runs use an anchored name
// selection excluding every TestRepositoryConfigNative case. Fixtures use a
// synthetic HOME under a disposable approved root, never owner HOME or profiles.
func repositoryConfigNativeFixture(t *testing.T) (clientport.Descriptor, string, string) {
	t.Helper()
	d := fixture(t)
	home := filepath.Join(d.Root, "home")
	repo := filepath.Join(home, "code", "repo")
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	return d, home, repo
}

func repositoryConfigNativeMutation(d clientport.Descriptor, op mutation.Operation) clientport.MutationRequest {
	return clientport.MutationRequest{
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
	read, err := w.Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: path,
	})
	if read != nil {
		t.Fatal("refused config disclosed response")
	}
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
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
		expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	}
}

func TestRepositoryConfigNativeHomeExclusionsAndAliases(t *testing.T) {
	d, home, repo := repositoryConfigNativeFixture(t)
	put(t, d, "home/.npmrc", []byte("synthetic-marker\n"))
	put(t, d, "home/code/repo/.npmrc", []byte("synthetic-marker\n"))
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
		searched, err := New(home).Search(context.Background(), clientport.SearchRequest{
			Workspace:    target,
			RelativePath: selected.path,
			Pattern:      "synthetic-marker",
		})
		if searched != nil {
			t.Fatal("refused config search disclosed response")
		}
		expectCode(t, err, "WORKSPACE_PATH_REFUSED")
		listed, err := New(home).List(context.Background(), clientport.ListRequest{
			Workspace:    target,
			RelativePath: ".",
		})
		if err != nil || slices.Contains(listed.Entries, ".npmrc") {
			t.Fatal("protected/excluded file listed", err)
		}
	}
	target := d
	target.Root = filepath.Join(home, ".npmrc")
	_, err := New(home).List(context.Background(), clientport.ListRequest{
		Workspace:    target,
		RelativePath: ".",
	})
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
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
	put(t, d, "home/.npmrc", []byte("synthetic-marker\n"))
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
	_, err := New(home).Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: ".npmrc",
	})
	expectCode(t, err, "WORKSPACE_NOT_FOUND")
}

// Reads/lists use real disposable filesystem descriptors. Mutation cases use the
// existing explicitly labelled syscall model: they are not native-write evidence.
func TestRootFilePolicyReadsAndListsApprovedNames(t *testing.T) {
	d := fixture(t)
	d.FilePolicy = authority.RootScopedFiles
	w, err := NewWithFilePolicy(d.Root, authority.RootScopedFiles)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".env", ".npmrc", ".git-credentials", ".netrc"} {
		put(t, d, name, []byte("SYNTHETIC_OWNER_APPROVED\n"))
		got, err := w.Read(context.Background(), clientport.ReadRequest{
			Workspace:    d,
			RelativePath: name,
		})
		if err != nil || got.Text != "SYNTHETIC_OWNER_APPROVED\n" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	listed, err := w.List(context.Background(), clientport.ListRequest{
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
		put(t, d, dir+"/fixture", []byte("SYNTHETIC\n"))
		if _, err := w.Read(context.Background(), clientport.ReadRequest{
			Workspace:    d,
			RelativePath: dir + "/fixture",
		}); err != nil {
			t.Fatal(dir, err)
		}
	}
	// Existing persisted callers do not silently acquire the new semantics.
	legacy := d
	legacy.FilePolicy = authority.LegacyProtectedFiles
	_, err = New(d.Root).Read(context.Background(), clientport.ReadRequest{
		Workspace:    legacy,
		RelativePath: ".env",
	})
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
}

func TestRootFilePolicyStillEnforcesExplicitScopeAndPhysicalBoundary(t *testing.T) {
	d := fixture(t)
	d.FilePolicy = authority.RootScopedFiles
	w, err := NewWithFilePolicy(d.Root, authority.RootScopedFiles)
	if err != nil {
		t.Fatal(err)
	}
	put(t, d, ".env", []byte("SYNTHETIC\n"))
	d.DeniedPaths = []string{".env"}
	_, err = w.Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: ".env",
	})
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	d.DeniedPaths = nil
	d.ExactFilePaths = []string{"other"}
	if _, err = w.Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: ".env",
	}); err == nil {
		t.Fatal("exact-file scope widened")
	}
	d.ExactFilePaths = nil
	for _, name := range []string{"../outside", "/outside", "nested/../.env"} {
		if _, err = w.Read(context.Background(), clientport.ReadRequest{
			Workspace:    d,
			RelativePath: name,
		}); err == nil {
			t.Fatalf("invalid path accepted: %s", name)
		}
	}
	if err := os.Symlink(".env", filepath.Join(d.Root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "link",
	}); err == nil {
		t.Fatal("unsandboxed File API followed a link")
	}
	// A stale saved pair is diagnostic only; links stay refused above.
	d.ApprovedRoot.Inode = "0"
	if _, err = w.Read(context.Background(), clientport.ReadRequest{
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

func TestRootFilePolicyMutationPreservesCASAndPublicationGuard(t *testing.T) {
	for _, name := range []string{".env", ".npmrc", ".git-credentials"} {
		t.Run(name, func(t *testing.T) {
			m, f := fakeMutable()
			m.filePolicy = authority.RootScopedFiles
			request := fakeRequest(mutation.Write{
				RelativePath: name,
				Content:      "SYNTHETIC\n",
			})
			request.Workspace.FilePolicy = authority.RootScopedFiles
			if _, err := m.Mutate(context.Background(), request); err != nil {
				t.Fatal(err)
			}
			if string(f.work.children[name].data) != "SYNTHETIC\n" {
				t.Fatal("approved name not written")
			}
			request.Operation = mutation.Edit{
				RelativePath:   name,
				ExpectedSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("SYNTHETIC\n"))),
				Edits: []mutation.TextEdit{{
					OldText: "SYNTHETIC",
					NewText: "EDITED",
				}},
			}
			if _, err := m.Mutate(context.Background(), request); err != nil {
				t.Fatal(err)
			}
			before := string(f.work.children[name].data)
			if _, err := m.Mutate(context.Background(), request); err == nil {
				t.Fatal("stale edit accepted")
			}
			if string(f.work.children[name].data) != before {
				t.Fatal("stale edit changed bytes")
			}
		})
	}
	for _, reason := range []string{"write-exclusion", "no-guard"} {
		t.Run(reason, func(t *testing.T) {
			m, f := fakeMutable()
			m.filePolicy = authority.RootScopedFiles
			request := fakeRequest(mutation.Write{
				RelativePath: ".env",
				Content:      "SYNTHETIC",
			})
			request.Workspace.FilePolicy = authority.RootScopedFiles
			switch reason {
			case "write-exclusion":
				request.Workspace.WriteDeniedPaths = []string{".env"}
			case "no-guard":
				request.BeforePublish = nil
			}
			if _, err := m.Mutate(context.Background(), request); err == nil {
				t.Fatal("mutation guard bypassed")
			}
			if f.swaps != 0 || f.links != 0 {
				t.Fatal("refused operation published")
			}
		})
	}
}

func TestRootFilePolicyAllowsGitNamesButNotExplicitDeniedMetadata(t *testing.T) {
	m, _ := fakeMutable()
	m.filePolicy = authority.RootScopedFiles
	d := fakeRequest(mutation.Write{}).Workspace
	d.FilePolicy = authority.RootScopedFiles
	for _, path := range []string{".git/config", "nested/.git/config", ".ssh/key"} {
		if err := m.policy(d, path); err != nil {
			t.Fatal(path, err)
		}
	}
	d.WriteDeniedPaths = []string{".git"}
	if err := m.policy(d, ".git/config"); err == nil {
		t.Fatal("explicit metadata denial removed")
	}
	legacy, _ := fakeMutable()
	if err := legacy.policy(fakeRequest(mutation.Write{}).Workspace, "nested/.git/config"); err == nil {
		t.Fatal("legacy metadata protection changed")
	}
	m.filePolicy = authority.FilePolicy(strings.Repeat("?", 2))
	if err := m.policy(d, "ordinary"); err == nil {
		t.Fatal("invalid constructor state accepted")
	}
}

// Pure parsing coverage is deliberately separate from the TestRootFilePolicy*
// tests that open real descriptors. These do not claim native file access.
func TestRootFilePolicyParsesNamesWithoutImplicitExclusions(t *testing.T) {
	for _, root := range []string{"/owner/home", "/owner/home/.ssh", "/repo"} {
		w, err := NewWithFilePolicy("/owner/home", authority.RootScopedFiles)
		if err != nil {
			t.Fatal(err)
		}
		p, err := w.parsePolicy(clientport.Descriptor{
			FilePolicy: authority.RootScopedFiles,
			Root:       root,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{".env", ".env.production", ".npmrc", ".ssh/key", ".git/config", ".codex/config.toml", ".claude/settings.json"} {
			if p.denies(strings.Split(name, "/")) || !p.permitsFile(name) {
				t.Fatalf("%s/%s silently excluded", root, name)
			}
		}
	}
}

func TestRootFilePolicyParsesOnlyExplicitRestrictions(t *testing.T) {
	w, _ := NewWithFilePolicy("/owner/home", authority.RootScopedFiles)
	p, err := w.parsePolicy(clientport.Descriptor{
		FilePolicy:     authority.RootScopedFiles,
		Root:           "/repo",
		DeniedPaths:    []string{".env", "private", "private"},
		ExactFilePaths: []string{".npmrc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.denied) != 2 || !p.denies([]string{".ENV"}) || !p.denies([]string{"private", "data"}) || p.denies([]string{".npmrc"}) || !p.permitsFile(".npmrc") || p.permitsFile("ordinary") {
		t.Fatal("explicit denial/exact scope was weakened or duplicated")
	}
	for _, bad := range []string{"../other", "/other", "./other"} {
		if _, err := w.parsePolicy(clientport.Descriptor{
			FilePolicy:  authority.RootScopedFiles,
			Root:        "/repo",
			DeniedPaths: []string{bad},
		}); err == nil {
			t.Fatal("bad policy path accepted")
		}
	}
}

func TestRootFilePolicyConstructorAndDescriptorMustMatch(t *testing.T) {
	for _, selected := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		w, err := NewWithFilePolicy("/owner/home", selected)
		if err != nil {
			t.Fatal(err)
		}
		for _, descriptor := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles, "unknown"} {
			_, err := w.parsePolicy(clientport.Descriptor{
				FilePolicy: descriptor,
				Root:       "/repo",
			})
			if (err == nil) != (selected == descriptor) {
				t.Fatal("constructor silently reinterpreted descriptor policy", selected, descriptor, err)
			}
			m, _ := fakeMutable()
			m.filePolicy = selected
			d := fakeRequest(mutation.Write{}).Workspace
			d.FilePolicy = descriptor
			if err := m.policy(d, "ordinary"); (err == nil) != (selected == descriptor) {
				t.Fatal("mutation constructor silently reinterpreted descriptor policy", selected, descriptor, err)
			}
		}
	}
}
