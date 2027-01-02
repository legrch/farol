package change

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/policy"
	"github.com/legrch/farol/tests/support/rootfixture"
)

func TestMutationInjectedCreateOnlyHashAbsentAndSpecialFiles(t *testing.T) {
	cases := []struct {
		name string
		code string
		file *fakeNode
		op   mutation.Operation
	}{
		{
			name: "create existing",
			code: "WORKSPACE_MUTATION_CONFLICT",
			op: mutation.Write{
				RelativePath: "note.md",
				Content:      "new",
			},
		},
		{
			name: "wrong hash",
			code: "WORKSPACE_MUTATION_CONFLICT",
			op: mutation.Write{
				RelativePath:   "note.md",
				Content:        "new",
				ExpectedSHA256: ptrHash(strings.Repeat("a", 64)),
			},
		},
		{
			name: "edit absent",
			code: "WORKSPACE_NOT_FOUND",
			op: mutation.Edit{
				RelativePath:   "note.md",
				ExpectedSHA256: strings.Repeat("a", 64),
				Edits: []mutation.TextEdit{{
					OldText: "old",
					NewText: "new",
				}},
			},
		},
		{
			name: "symlink",
			code: "WORKSPACE_PATH_REFUSED",
			op: mutation.Write{
				RelativePath: "note.md",
				Content:      "new",
			},
		},
		{
			name: "hardlink",
			code: "WORKSPACE_PATH_REFUSED",
			op: mutation.Write{
				RelativePath: "note.md",
				Content:      "new",
			},
		},
		{
			name: "FIFO",
			code: "WORKSPACE_NOT_A_FILE",
			op: mutation.Write{
				RelativePath: "note.md",
				Content:      "new",
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, f := fakeMutable()
			if c.name != "edit absent" {
				n := f.file("old")
				switch c.name {
				case "symlink":
					n.v.mode = unix.S_IFLNK | 0777
				case "hardlink":
					n.v.links = 2
				case "FIFO":
					n.v.mode = unix.S_IFIFO | 0600
				}
				f.work.children["note.md"] = n
			}
			_, err := m.Mutate(context.Background(), fakeRequest(c.op))
			nativeCode(t, err, c.code)
			if f.links != 0 || f.swaps != 0 || f.mkdirs != 0 {
				t.Fatal("invalid preimage effected")
			}
		})
	}
}

func ptrHash(s string) *string { return &s }

func TestMutationInjectedExclusionsRootParentAndGuard(t *testing.T) {
	for _, path := range []string{".ssh/key", ".git/config", "nested/.git/config", ".ENV", "blocked/note.md"} {
		m, f := fakeMutable()
		r := fakeRequest(mutation.Write{
			RelativePath: path,
			Content:      "new",
		})
		r.Workspace.WriteDeniedPaths = []string{"blocked"}
		_, err := m.Mutate(context.Background(), r)
		nativeCode(t, err, "WORKSPACE_PATH_REFUSED")
		if f.mkdirs != 0 {
			t.Fatal("excluded mkdir")
		}
	}
	m, f := fakeMutable()
	r := fakeRequest(mutation.Write{
		RelativePath: "note.md",
		Content:      "new",
	})
	// A stale saved pair no longer refuses a write at the approved path.
	r.Workspace.ApprovedRoot.Device, r.Workspace.ApprovedRoot.Inode = "1", "99"
	_, err := m.Mutate(context.Background(), r)
	if err != nil {
		t.Fatalf("stale saved identity refused: %v", err)
	}
	_ = f
	m, f = fakeMutable()
	r = fakeRequest(mutation.Write{
		RelativePath: "note.md",
		Content:      "new",
	})
	r.BeforePublish = nil
	_, err = m.Mutate(context.Background(), r)
	nativeCode(t, err, "WORKSPACE_PATH_REFUSED")
	if f.mkdirs != 0 {
		t.Fatal("nil guard effect")
	}
	m, f = fakeMutable()
	checks := 0
	r = fakeRequest(mutation.Write{
		RelativePath: "note.md",
		Content:      "new",
	})
	r.BeforePublish = func(context.Context) error {
		checks++
		if checks == 3 {
			return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
		}
		return nil
	}
	_, err = m.Mutate(context.Background(), r)
	nativeCode(t, err, "AUTHORITY_EXPIRED")
	if f.links != 0 || f.swaps != 0 || stageOf(f) != nil {
		t.Fatal("expired publication")
	}
	m, f = fakeMutable()
	r = fakeRequest(mutation.Write{
		RelativePath: "nested/note.md",
		Content:      "new",
	})
	checks = 0
	r.BeforePublish = func(context.Context) error {
		checks++
		if checks == 3 {
			return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
		}
		return nil
	}
	_, err = m.Mutate(context.Background(), r)
	nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if f.work.children["nested"] == nil || f.links != 0 {
		t.Fatal("parent effect lost")
	}
}

// What can be refused from the request alone is refused before a parent folder
// is made.
func TestMutationInjectedRefusalsBeforeAnyEffect(t *testing.T) {
	for _, c := range []struct {
		name   string
		code   string
		change func(*clientport.MutateParams) context.Context
	}{
		{"content that is not text", "WORKSPACE_INVALID_REQUEST", func(r *clientport.MutateParams) context.Context {
			r.Operation = mutation.Write{
				RelativePath: "nested/note.md",
				Content:      "\xff",
			}
			return context.Background()
		}},
		{"cancelled already", "WORKSPACE_MUTATION_CANCELLED", func(*clientport.MutateParams) context.Context {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx
		}},
		{"more exclusions than are enforced", "WORKSPACE_POLICY_TOO_LARGE", func(r *clientport.MutateParams) context.Context {
			for i := range 64 {
				r.Workspace.WriteDeniedPaths = append(r.Workspace.WriteDeniedPaths, fmt.Sprintf("excluded-%d", i))
			}
			return context.Background()
		}},
		{"approved folder without its identity", "WORKSPACE_INVALID_REQUEST", func(r *clientport.MutateParams) context.Context {
			r.Workspace.ApprovedRoot.Inode = ""
			return context.Background()
		}},
		{"root outside the approved folder", "WORKSPACE_INVALID_REQUEST", func(r *clientport.MutateParams) context.Context {
			r.Workspace.ApprovedRoot.Path = "/other"
			return context.Background()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, f := fakeMutable()
			r := fakeRequest(mutation.Write{
				RelativePath: "nested/note.md",
				Content:      "new",
			})
			ctx := c.change(&r)
			_, err := m.Mutate(ctx, r)
			nativeCode(t, err, c.code)
			if f.mkdirs+f.links+f.swaps+f.unlinks != 0 || len(f.work.children) != 0 || len(f.handles) != 0 {
				t.Fatal("a refused write had an effect")
			}
		})
	}
}

// newMutable is the writer of a grant that names no file policy.
func newMutable(t testing.TB, home string) *Mutable {
	t.Helper()
	m, err := NewMutable(home, authority.LegacyProtectedFiles)
	if err != nil {
		t.Fatal(err)
	}
	return m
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
			rootfixture.Code(t, m.policy(excluded, path), "WORKSPACE_PATH_REFUSED")
		}
	}
	d.Root = "/Users/example"
	rootfixture.Code(t, m.policy(d, ".NPMRC"), "WORKSPACE_PATH_REFUSED")
	d.Root = "/Users"
	rootfixture.Code(t, m.policy(d, "EXAMPLE/.npmrc"), "WORKSPACE_PATH_REFUSED")
	for _, path := range []string{".git/config", "nested/.GIT/config", ".ssh/config"} {
		d.Root = "/repo"
		rootfixture.Code(t, m.policy(d, path), "WORKSPACE_PATH_REFUSED")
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

func TestRootFilePolicyConstructorAndDescriptorMustMatch(t *testing.T) {
	for _, selected := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		for _, descriptor := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles, "unknown"} {
			_, err := policy.Parse("/owner/home", selected, clientport.Descriptor{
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
