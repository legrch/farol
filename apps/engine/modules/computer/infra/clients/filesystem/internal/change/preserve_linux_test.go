package change

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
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
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/tests/support/rootfixture"
)

// editNote edits note.md of d from "old" to "new" with the native producer.
func editNote(d clientport.Descriptor) error {
	return mutateNote(d, mutation.Edit{
		RelativePath:   "note.md",
		ExpectedSHA256: digest.Of([]byte("old")),
		Edits: []mutation.TextEdit{{
			OldText: "old",
			NewText: "new",
		}},
	})
}

func mutateNote(d clientport.Descriptor, operation mutation.Operation) error {
	request := clientport.MutateParams{
		Workspace: clientport.MutationDescriptor{
			WorkspaceID:  d.WorkspaceID,
			Root:         d.Root,
			ApprovedRoot: d.ApprovedRoot,
		},
		Operation:     operation,
		BeforePublish: func(context.Context) error { return nil },
		WithPublication: func(_ context.Context, publish func() error) error {
			return publish()
		},
	}
	m, err := NewMutable(d.Root+"-home", authority.LegacyProtectedFiles)
	if err != nil {
		return err
	}
	_, err = m.Mutate(context.Background(), request)
	return err
}

func noteFixture(t *testing.T) (clientport.Descriptor, string) {
	t.Helper()
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "note.md", []byte("old"))
	path := filepath.Join(d.Root, "note.md")
	if err := unix.Setxattr(path, "user.probe", []byte("1"), 0); err != nil {
		t.Skip("the temporary directory takes no extended attributes:", err)
	}
	if err := unix.Removexattr(path, "user.probe"); err != nil {
		t.Fatal(err)
	}
	return d, path
}

func attribute(t *testing.T, path, name string) []byte {
	t.Helper()
	value := make([]byte, 4096)
	n, err := unix.Getxattr(path, name, value)
	if errors.Is(err, unix.ENODATA) {
		return nil
	}
	if err != nil {
		t.Fatal(name, err)
	}
	return value[:n]
}

// accessList is the value of system.posix_acl_access that also lets the user
// named read and write.
func accessList(named uint32) []byte {
	value := binary.LittleEndian.AppendUint32(nil, 2)
	for _, entry := range []struct {
		tag    uint16
		rights uint16
		id     uint32
	}{{0x01, 6, ^uint32(0)}, {0x02, 6, named}, {0x04, 4, ^uint32(0)}, {0x10, 6, ^uint32(0)}, {0x20, 0, ^uint32(0)}} {
		value = binary.LittleEndian.AppendUint16(value, entry.tag)
		value = binary.LittleEndian.AppendUint16(value, entry.rights)
		value = binary.LittleEndian.AppendUint32(value, entry.id)
	}
	return value
}

func replaced(t *testing.T, path string, before unix.Stat_t) unix.Stat_t {
	t.Helper()
	if content, err := os.ReadFile(path); err != nil || string(content) != "new" {
		t.Fatalf("not edited: %q %v", content, err)
	}
	var after unix.Stat_t
	if err := unix.Stat(path, &after); err != nil {
		t.Fatal(err)
	}
	if after.Ino == before.Ino || after.Mode != before.Mode {
		t.Fatalf("mode %o became %o", before.Mode, after.Mode)
	}
	return after
}

func statOf(t *testing.T, path string) unix.Stat_t {
	t.Helper()
	var s unix.Stat_t
	if err := unix.Stat(path, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestEditKeepsExtendedAttributes(t *testing.T) {
	d, path := noteFixture(t)
	values := map[string][]byte{
		"user.xdg.tags":    []byte("work,later"),
		"user.xdg.comment": []byte("kept"),
		"user.empty":       {},
	}
	for name, value := range values {
		if err := unix.Setxattr(path, name, value, 0); err != nil {
			t.Fatal(err)
		}
	}
	// A file without a write bit keeps its attributes too.
	if err := os.Chmod(path, 0444); err != nil {
		t.Fatal(err)
	}
	before := statOf(t, path)
	if err := editNote(d); err != nil {
		t.Fatal(err)
	}
	replaced(t, path, before)
	for name, value := range values {
		if got := attribute(t, path, name); got == nil || !bytes.Equal(got, value) {
			t.Fatalf("%s: %q", name, got)
		}
	}
}

func TestEditKeepsTheAccessList(t *testing.T) {
	d, path := noteFixture(t)
	list := accessList(65534)
	if err := unix.Setxattr(path, posixAccessList, list, 0); err != nil {
		t.Skip("the temporary directory takes no access lists:", err)
	}
	if err := unix.Setxattr(path, "user.xdg.tags", []byte("shared"), 0); err != nil {
		t.Fatal(err)
	}
	before := statOf(t, path)
	if err := editNote(d); err != nil {
		t.Fatal(err)
	}
	replaced(t, path, before)
	if got := attribute(t, path, posixAccessList); !bytes.Equal(got, list) {
		t.Fatalf("access list: %x want %x", got, list)
	}
	if string(attribute(t, path, "user.xdg.tags")) != "shared" {
		t.Fatal("lost the tag beside the list")
	}
}

// The directory's default list would give the new file a right that the old
// one did not give.
func TestEditTakesNoInheritedAccessList(t *testing.T) {
	d, path := noteFixture(t)
	// The stage directory takes the list too, and its owner has to enter it.
	list := accessList(65534)
	list[6] = 7
	if err := unix.Setxattr(d.Root, "system.posix_acl_default", list, 0); err != nil {
		t.Skip("the temporary directory takes no access lists:", err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	before := statOf(t, path)
	if err := editNote(d); err != nil {
		t.Fatal(err)
	}
	replaced(t, path, before)
	if got := attribute(t, path, posixAccessList); got != nil {
		t.Fatalf("inherited access list: %x", got)
	}
}

func TestEditKeepsTheGroup(t *testing.T) {
	d, path := noteFixture(t)
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	other := slices.IndexFunc(groups, func(group int) bool { return group != os.Getgid() })
	if other < 0 {
		t.Skip("the account has one group")
	}
	if err := os.Chown(path, -1, groups[other]); err != nil {
		t.Skip("the group cannot be set:", err)
	}
	if err := os.Chmod(path, 0660); err != nil {
		t.Fatal(err)
	}
	before := statOf(t, path)
	if err := editNote(d); err != nil {
		t.Fatal(err)
	}
	if after := replaced(t, path, before); after.Gid != before.Gid {
		t.Fatalf("group %d became %d", before.Gid, after.Gid)
	}
}

func TestEditRefusesMoreAttributesThanItCopies(t *testing.T) {
	d, path := noteFixture(t)
	for i := range keptAttributes + 1 {
		if err := unix.Setxattr(path, "user.n"+strconv.Itoa(i), nil, 0); err != nil {
			t.Skip("the filesystem holds fewer attributes:", err)
		}
	}
	before := statOf(t, path)
	rootfixture.Code(t, editNote(d), "WORKSPACE_METADATA_NOT_KEPT")
	if after := statOf(t, path); after.Ino != before.Ino || after.Ctim != before.Ctim {
		t.Fatal("the refused edit touched the file")
	}
	entries, err := os.ReadDir(d.Root)
	if err != nil || len(entries) != 1 {
		t.Fatal("the refused edit left something", entries, err)
	}
}

func TestReadAttributesIsBounded(t *testing.T) {
	_, path := noteFixture(t)
	for _, name := range []string{"user.one", "user.two"} {
		if err := unix.Setxattr(path, name, []byte("12345678"), 0); err != nil {
			t.Fatal(err)
		}
	}
	fd, err := unix.Open(path, unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	if got, err := readAttributes(fd, 2, 16); err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}
	for _, limit := range [][2]int{{1, 16}, {2, 15}} {
		_, err := readAttributes(fd, limit[0], limit[1])
		rootfixture.Code(t, err, "WORKSPACE_METADATA_NOT_KEPT")
	}
}

func TestAttributeKinds(t *testing.T) {
	for name, want := range map[string]attributeKind{
		"user.xdg.tags":       attributeDescribes,
		"security.selinux":    attributeGuards,
		"security.capability": attributeGuards,
		posixAccessList:       attributeGuards,
		"system.nfs4_acl":     attributeGuards,
		"security.ima":        attributeSystem,
		"security.evm":        attributeSystem,
	} {
		if got := classifyAttribute(name); got != want {
			t.Fatal(name, got)
		}
	}
	for _, c := range []struct {
		kept    keptMetadata
		decides bool
	}{
		{keptMetadata{mode: 0644}, false},
		{keptMetadata{mode: 0600}, false},
		{keptMetadata{mode: 0640}, true},
		{keptMetadata{mode: 0604}, true},
		{keptMetadata{mode: unix.S_ISGID | 0755}, true},
		{keptMetadata{
			mode:       0644,
			attributes: []extendedAttribute{{name: posixAccessList}},
		}, true},
	} {
		if groupDecides(c.kept) != c.decides {
			t.Fatalf("group of %o", c.kept.mode)
		}
	}
}

// A folder whose default access list takes from the owner what the stage needs
// is edited all the same, or refused with nothing left in it.
func TestEditUnderADefaultListThatTakesFromTheOwner(t *testing.T) {
	for name, test := range map[string]struct {
		owner   byte
		refused bool
	}{
		"no search": {owner: 6},
		"no write":  {owner: 5},
		"no read":   {owner: 3, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			d, path := noteFixture(t)
			if err := unix.Setxattr(path, "user.xdg.tags", []byte("shared"), 0); err != nil {
				t.Fatal(err)
			}
			list := accessList(65534)
			list[6] = test.owner
			if err := unix.Setxattr(d.Root, "system.posix_acl_default", list, 0); err != nil {
				t.Skip("the temporary directory takes no access lists:", err)
			}
			err := editNote(d)
			want := "new"
			if test.refused {
				want = "old"
				nativeCode(t, err, "WORKSPACE_PATH_REFUSED")
			} else if err != nil {
				t.Fatal(err)
			}
			if content, err := os.ReadFile(path); err != nil || string(content) != want {
				t.Fatalf("content %q %v", content, err)
			}
			if string(attribute(t, path, "user.xdg.tags")) != "shared" {
				t.Fatal("the tag was lost")
			}
			names, err := os.ReadDir(d.Root)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range names {
				if stageName(entry.Name()) {
					t.Fatal("a stage is left:", entry.Name())
				}
			}
		})
	}
}

// Removal stages the file it removes, in the same kind of directory as an edit.
func TestRemoveUnderADefaultListThatTakesFromTheOwner(t *testing.T) {
	for name, test := range map[string]struct {
		owner   byte
		refused bool
	}{
		"no search": {owner: 6},
		"no write":  {owner: 5},
		"no read":   {owner: 3, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			d, path := noteFixture(t)
			list := accessList(65534)
			list[6] = test.owner
			if err := unix.Setxattr(d.Root, "system.posix_acl_default", list, 0); err != nil {
				t.Skip("the temporary directory takes no access lists:", err)
			}
			err := mutateNote(d, mutation.Remove{
				RelativePath:   "note.md",
				ExpectedSHA256: digest.Of([]byte("old")),
			})
			if test.refused {
				nativeCode(t, err, "WORKSPACE_PATH_REFUSED")
			} else if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) == test.refused {
				t.Fatal("the file", err)
			}
			names, err := os.ReadDir(d.Root)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range names {
				if stageName(entry.Name()) {
					t.Fatal("a stage is left:", entry.Name())
				}
			}
		})
	}
}

// A kernel without renameat2 is a refusal with no effect, never an unknown
// outcome. The answer is injected: no such kernel is available to a test.
type missingRenameFS struct {
	*fakeMutationFS
}

func (missingRenameFS) swap(int, string, int, string) error {
	return descriptor.Unimplemented(unix.ENOSYS)
}

func (missingRenameFS) moveExclusive(int, string, int, string) error {
	return descriptor.Unimplemented(unix.ENOSYS)
}

func TestMutationMissingRenameRefusesWithoutEffect(t *testing.T) {
	hash := digest.Of([]byte("old"))
	for _, c := range []struct {
		name string
		code string
		op   mutation.Operation
	}{
		{"exchange", "WORKSPACE_PATH_REFUSED", mutation.Write{
			RelativePath:   "note.md",
			Content:        "new",
			ExpectedSHA256: &hash,
		}},
		{"exclusive", "WORKSPACE_MUTATION_CONFLICT", mutation.Remove{
			RelativePath:   "note.md",
			ExpectedSHA256: hash,
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, f := fakeMutable()
			original := f.file("old")
			f.work.children["note.md"] = original
			m.fs = missingRenameFS{f}
			out, err := m.Mutate(context.Background(), fakeRequest(c.op))
			nativeCode(t, err, c.code)
			if out != nil || f.work.children["note.md"] != original || string(original.data) != "old" || stageOf(f) != nil {
				t.Fatal("a missing rename had an effect or left a stage")
			}
		})
	}
}
