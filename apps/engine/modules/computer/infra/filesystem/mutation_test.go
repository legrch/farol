package filesystem

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
)

func TestMutationInjectedCreateOnlyHashAbsentAndSpecialFiles(t *testing.T) {
	cases := []struct {
		name, code string
		file       *fakeNode
		op         mutation.Operation
	}{
		{name: "create existing", code: "WORKSPACE_MUTATION_CONFLICT", op: mutation.Write{RelativePath: "note.md", Content: "new"}},
		{name: "wrong hash", code: "WORKSPACE_MUTATION_CONFLICT", op: mutation.Write{RelativePath: "note.md", Content: "new", ExpectedSHA256: ptrHash(strings.Repeat("a", 64))}},
		{name: "edit absent", code: "WORKSPACE_NOT_FOUND", op: mutation.Edit{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64), Edits: []mutation.TextEdit{{OldText: "old", NewText: "new"}}}},
		{name: "symlink", code: "WORKSPACE_PATH_REFUSED", op: mutation.Write{RelativePath: "note.md", Content: "new"}},
		{name: "hardlink", code: "WORKSPACE_PATH_REFUSED", op: mutation.Write{RelativePath: "note.md", Content: "new"}},
		{name: "FIFO", code: "WORKSPACE_NOT_A_FILE", op: mutation.Write{RelativePath: "note.md", Content: "new"}},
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
		r := fakeRequest(mutation.Write{RelativePath: path, Content: "new"})
		r.Workspace.WriteDeniedPaths = []string{"blocked"}
		_, err := m.Mutate(context.Background(), r)
		nativeCode(t, err, "WORKSPACE_PATH_REFUSED")
		if f.mkdirs != 0 {
			t.Fatal("excluded mkdir")
		}
	}
	m, f := fakeMutable()
	r := fakeRequest(mutation.Write{RelativePath: "note.md", Content: "new"})
	// A stale saved pair no longer refuses a write at the approved path.
	r.Workspace.ApprovedRoot.Device, r.Workspace.ApprovedRoot.Inode = "1", "99"
	_, err := m.Mutate(context.Background(), r)
	if err != nil {
		t.Fatalf("stale saved identity refused: %v", err)
	}
	_ = f
	m, f = fakeMutable()
	r = fakeRequest(mutation.Write{RelativePath: "note.md", Content: "new"})
	r.BeforePublish = nil
	_, err = m.Mutate(context.Background(), r)
	nativeCode(t, err, "WORKSPACE_PATH_REFUSED")
	if f.mkdirs != 0 {
		t.Fatal("nil guard effect")
	}
	m, f = fakeMutable()
	checks := 0
	r = fakeRequest(mutation.Write{RelativePath: "note.md", Content: "new"})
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
	r = fakeRequest(mutation.Write{RelativePath: "nested/note.md", Content: "new"})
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
func TestMutationInjectedParentSubstitutionBeforePublication(t *testing.T) {
	m, f := fakeMutable()
	r := fakeRequest(mutation.Write{RelativePath: "note.md", Content: "new"})
	checks := 0
	r.BeforePublish = func(context.Context) error {
		checks++
		if checks == 3 {
			f.rootNode.children["work"] = f.directory(0700)
		}
		return nil
	}
	_, err := m.Mutate(context.Background(), r)
	nativeCode(t, err, "WORKSPACE_ROOT_CHANGED")
	if f.links != 0 || f.swaps != 0 {
		t.Fatal("published under displaced root")
	}
}

func TestMutationRootWritableByOthersIsAllowedButForeignOwnerRefused(t *testing.T) {
	for _, mode := range []uint32{0775, 0777} {
		m, f := fakeMutable()
		f.work.v.mode = unix.S_IFDIR | mode
		if _, err := m.Mutate(context.Background(), fakeRequest(mutation.Write{RelativePath: "note.md", Content: "old"})); err != nil || string(f.work.children["note.md"].data) != "old" {
			t.Fatalf("mode %o root refused: %v", mode, err)
		}
		if len(f.handles) != 0 {
			t.Fatal("leaked descriptors")
		}
	}
	m, f := fakeMutable()
	f.work.v.uid = 7
	_, err := m.Mutate(context.Background(), fakeRequest(mutation.Write{RelativePath: "note.md", Content: "old"}))
	nativeCode(t, err, "WORKSPACE_PATH_REFUSED")
	if len(f.handles) != 0 || f.work.children["note.md"] != nil {
		t.Fatal("foreign-owned mutation root wrote or leaked")
	}
}

// What can be refused from the request alone is refused before a parent folder
// is made.
func TestMutationInjectedRefusalsBeforeAnyEffect(t *testing.T) {
	for _, c := range []struct {
		name, code string
		change     func(*store.MutationRequest) context.Context
	}{
		{"content that is not text", "WORKSPACE_INVALID_REQUEST", func(r *store.MutationRequest) context.Context {
			r.Operation = mutation.Write{RelativePath: "nested/note.md", Content: "\xff"}
			return context.Background()
		}},
		{"cancelled already", "WORKSPACE_MUTATION_CANCELLED", func(*store.MutationRequest) context.Context {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx
		}},
		{"more exclusions than are enforced", "WORKSPACE_POLICY_TOO_LARGE", func(r *store.MutationRequest) context.Context {
			for i := range 64 {
				r.Workspace.WriteDeniedPaths = append(r.Workspace.WriteDeniedPaths, fmt.Sprintf("excluded-%d", i))
			}
			return context.Background()
		}},
		{"approved folder without its identity", "WORKSPACE_INVALID_REQUEST", func(r *store.MutationRequest) context.Context {
			r.Workspace.ApprovedRoot.Inode = ""
			return context.Background()
		}},
		{"root outside the approved folder", "WORKSPACE_INVALID_REQUEST", func(r *store.MutationRequest) context.Context {
			r.Workspace.ApprovedRoot.Path = "/other"
			return context.Background()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, f := fakeMutable()
			r := fakeRequest(mutation.Write{RelativePath: "nested/note.md", Content: "new"})
			ctx := c.change(&r)
			_, err := m.Mutate(ctx, r)
			nativeCode(t, err, c.code)
			if f.mkdirs+f.links+f.swaps+f.unlinks != 0 || len(f.work.children) != 0 || len(f.handles) != 0 {
				t.Fatal("a refused write had an effect")
			}
		})
	}
}
