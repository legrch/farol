package change

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/tests/support/rootfixture"
)

func editNote(t *testing.T, d clientport.Descriptor) error {
	t.Helper()
	request := clientport.MutateParams{
		Workspace: clientport.MutationDescriptor{
			WorkspaceID:  d.WorkspaceID,
			Root:         d.Root,
			ApprovedRoot: d.ApprovedRoot,
		},
		Operation: mutation.Edit{
			RelativePath:   "note.md",
			ExpectedSHA256: digest.Of([]byte("old")),
			Edits: []mutation.TextEdit{{
				OldText: "old",
				NewText: "new",
			}},
		},
		BeforePublish: func(context.Context) error { return nil },
		WithPublication: func(_ context.Context, publish func() error) error {
			return publish()
		},
	}
	_, err := newMutable(t, d.Root+"-home").Mutate(context.Background(), request)
	return err
}

func noteFixture(t *testing.T) (clientport.Descriptor, string) {
	t.Helper()
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "note.md", []byte("old"))
	return d, filepath.Join(d.Root, "note.md")
}

func addEntry(t *testing.T, path, entry string) {
	t.Helper()
	if out, err := exec.Command("/bin/chmod", "+a", entry, path).CombinedOutput(); err != nil {
		t.Skipf("the volume takes no access lists: %v %s", err, out)
	}
	// An entry that denies delete would stop the directory's removal.
	t.Cleanup(func() { _ = exec.Command("/bin/chmod", "-N", path).Run() })
}

func accessListOf(t *testing.T, path string) []byte {
	t.Helper()
	fd, err := unix.Open(path, unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	list, err := readAccessList(fd)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestEditKeepsAttributesFlagsAndCreationDate(t *testing.T) {
	d, path := noteFixture(t)
	values := map[string][]byte{
		"com.apple.quarantine":                    []byte("0081;00000000;Fixture;"),
		"com.apple.metadata:_kMDItemUserTags":     []byte("bplist00fixture"),
		"com.apple.metadata:kMDItemFinderComment": []byte("bplist00comment"),
	}
	for name, value := range values {
		if err := unix.Setxattr(path, name, value, 0); err != nil {
			t.Fatal(name, err)
		}
	}
	born := time.Unix(946684800, 0)
	if err := os.Chtimes(path, born, born); err != nil { // an earlier mtime moves the creation date
		t.Fatal(err)
	}
	if err := unix.Chflags(path, unix.UF_HIDDEN|unix.UF_NODUMP); err != nil {
		t.Fatal(err)
	}
	var before unix.Stat_t
	if err := unix.Stat(path, &before); err != nil {
		t.Fatal(err)
	}
	if err := editNote(t, d); err != nil {
		t.Fatal(err)
	}
	var after unix.Stat_t
	if err := unix.Stat(path, &after); err != nil {
		t.Fatal(err)
	}
	if after.Btim != before.Btim || after.Flags&(unix.UF_HIDDEN|unix.UF_NODUMP) != unix.UF_HIDDEN|unix.UF_NODUMP || after.Gid != before.Gid || after.Mode != before.Mode {
		t.Fatalf("lost: %+v then %+v", before, after)
	}
	for name, value := range values {
		got := make([]byte, 1024)
		n, err := unix.Getxattr(path, name, got)
		if err != nil || !bytes.Equal(got[:n], value) {
			t.Fatal(name, got[:max(n, 0)], err)
		}
	}
}

func TestEditKeepsTheAccessList(t *testing.T) {
	d, path := noteFixture(t)
	addEntry(t, path, "everyone allow read")
	before := accessListOf(t, path)
	if before == nil {
		t.Fatal("the list was not read")
	}
	if err := editNote(t, d); err != nil {
		t.Fatal(err)
	}
	if after := accessListOf(t, path); !sameList(before, after) {
		t.Fatalf("access list: %x want %x", after, before)
	}
}

func TestEditTakesNoInheritedAccessList(t *testing.T) {
	d, path := noteFixture(t)
	addEntry(t, d.Root, "everyone allow read,file_inherit,directory_inherit")
	if accessListOf(t, path) != nil {
		t.Fatal("the old file already has a list")
	}
	if err := editNote(t, d); err != nil {
		t.Fatal(err)
	}
	if got := accessListOf(t, path); got != nil {
		t.Fatalf("inherited access list: %x", got)
	}
}

func TestEditRefusesWhatItCannotReplace(t *testing.T) {
	for name, lock := range map[string]func(*testing.T, string){
		"immutable": func(t *testing.T, path string) {
			if err := unix.Chflags(path, unix.UF_IMMUTABLE); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = unix.Chflags(path, 0) })
		},
		"append only": func(t *testing.T, path string) {
			if err := unix.Chflags(path, unix.UF_APPEND); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = unix.Chflags(path, 0) })
		},
		"an entry that denies delete": func(t *testing.T, path string) { addEntry(t, path, "everyone deny delete") },
	} {
		t.Run(name, func(t *testing.T) {
			d, path := noteFixture(t)
			lock(t, path)
			rootfixture.Code(t, editNote(t, d), "WORKSPACE_METADATA_NOT_KEPT")
			if content, err := os.ReadFile(path); err != nil || string(content) != "old" {
				t.Fatal("changed", content, err)
			}
			if entries, err := os.ReadDir(d.Root); err != nil || len(entries) != 1 {
				t.Fatal("the refused edit left something", entries, err)
			}
		})
	}
}

// The folder's inheritable list reaches neither the stage nor the candidate,
// which holds the new content before the exchange. A new file still takes it.
func TestReplacementContentNeverTakesTheFoldersList(t *testing.T) {
	d, path := noteFixture(t)
	addEntry(t, d.Root, "everyone allow read,file_inherit,directory_inherit")
	staged := 0
	request := clientport.MutateParams{
		Workspace: clientport.MutationDescriptor{
			WorkspaceID:  d.WorkspaceID,
			Root:         d.Root,
			ApprovedRoot: d.ApprovedRoot,
		},
		Operation: mutation.Edit{
			RelativePath:   "note.md",
			ExpectedSHA256: digest.Of([]byte("old")),
			Edits: []mutation.TextEdit{{
				OldText: "old",
				NewText: "new",
			}},
		},
		BeforePublish: func(context.Context) error {
			candidates, err := filepath.Glob(filepath.Join(d.Root, "*", "candidate"))
			if err != nil {
				return err
			}
			for _, candidate := range candidates {
				staged++
				for _, held := range []string{filepath.Dir(candidate), candidate} {
					if list := accessListOf(t, held); list != nil {
						t.Errorf("%s has the folder's list: %x", filepath.Base(held), list)
					}
				}
			}
			return nil
		},
		WithPublication: func(_ context.Context, publish func() error) error { return publish() },
	}
	if _, err := newMutable(t, d.Root+"-home").Mutate(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if staged == 0 {
		t.Fatal("the candidate was never seen")
	}
	if got := accessListOf(t, path); got != nil {
		t.Fatalf("inherited access list: %x", got)
	}
	created := clientport.MutateParams{
		Workspace: request.Workspace,
		Operation: mutation.Write{
			RelativePath: "new.md",
			Content:      "new",
		},
		BeforePublish:   func(context.Context) error { return nil },
		WithPublication: request.WithPublication,
	}
	if _, err := newMutable(t, d.Root+"-home").Mutate(context.Background(), created); err != nil {
		t.Fatal(err)
	}
	if accessListOf(t, filepath.Join(d.Root, "new.md")) == nil {
		t.Fatal("a new file lost the folder's list")
	}
}

// An inheritable entry that denies attributes would cost a replacement the
// ones it copies.
func TestEditKeepsTagsUnderAFolderThatDeniesAttributes(t *testing.T) {
	d, path := noteFixture(t)
	const tags = "com.apple.metadata:_kMDItemUserTags"
	if err := unix.Setxattr(path, tags, []byte("bplist00fixture"), 0); err != nil {
		t.Fatal(err)
	}
	addEntry(t, d.Root, "everyone deny writeextattr,file_inherit,directory_inherit")
	if err := editNote(t, d); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 64)
	n, err := unix.Getxattr(path, tags, got)
	if err != nil || string(got[:n]) != "bplist00fixture" {
		t.Fatal("lost the tags:", got[:max(n, 0)], err)
	}
}
