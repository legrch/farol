package filesystem

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestReadPathRefusalReportsSafeReason(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		stage  string
		reason string
	}{
		{"policy", "policy", "policy_denied"},
		{"symlink", "target", "link_not_supported"},
		{"hardlink", "target", "hardlink_not_supported"},
		{"ancestor-symlink", "ancestor", "link_not_supported"},
		{"unsafe-root", "root", "unsafe_root"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			d := fixture(t)
			put(t, d, "original.md", []byte("disposable"))
			name := "original.md"
			switch scenario.name {
			case "policy":
				d.DeniedPaths = []string{name}
			case "symlink":
				name = "link.md"
				if err := os.Symlink("original.md", filepath.Join(d.Root, name)); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				name = "hard.md"
				if err := os.Link(filepath.Join(d.Root, "original.md"), filepath.Join(d.Root, name)); err != nil {
					t.Fatal(err)
				}
			case "ancestor-symlink":
				if err := os.Mkdir(filepath.Join(d.Root, "real"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("real", filepath.Join(d.Root, "alias")); err != nil {
					t.Fatal(err)
				}
				name = "alias/note.md"
			case "unsafe-root":
				// Owner decision D49: a root other users can write to is allowed; a
				// root that another user owns is the unsafe one.
				d = foreignOwnedRoot(t)
			}
			out, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
				Workspace:    d,
				RelativePath: name,
			})
			var failure *domain.AuthorityFailure
			if out != nil || !errors.As(err, &failure) || failure.Code != "WORKSPACE_PATH_REFUSED" || failure.Retry != "never" || failure.Stage != scenario.stage || failure.Reason != scenario.reason {
				t.Fatalf("wrong refusal: %+v, %v", out, err)
			}
		})
	}
}

func TestOpenPermissionErrorsAreClassifiedWithoutRawDetails(t *testing.T) {
	for _, cause := range []error{unix.EACCES, unix.EPERM} {
		var failure *domain.AuthorityFailure
		if !errors.As(openAtError(cause, "target"), &failure) || failure.Code != "WORKSPACE_PATH_REFUSED" || failure.Stage != "target" || failure.Reason != "os_permission_denied" || failure.Retry != "never" {
			t.Fatalf("wrong permission classification: %+v", failure)
		}
	}
	expectCode(t, openAtError(unix.ENOENT, "target"), "WORKSPACE_NOT_FOUND")
}

func TestReadRejectsLinksAndFIFO(t *testing.T) {
	d := fixture(t)
	put(t, d, "note.md", []byte("note"))
	if err := os.Symlink("note.md", filepath.Join(d.Root, "link.md")); err != nil {
		t.Fatal(err)
	}
	_, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "link.md",
	})
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	if err := os.Link(filepath.Join(d.Root, "note.md"), filepath.Join(d.Root, "hard.md")); err != nil {
		t.Fatal(err)
	}
	_, err = New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "hard.md",
	})
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	if err := unix.Mkfifo(filepath.Join(d.Root, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "fifo",
	})
	expectCode(t, err, "WORKSPACE_NOT_A_FILE")
}

// The folder a read opened stays the one it reads: a link put at its name leads
// nowhere, and the file it names outside the root is not told.
func TestReadStaysInTheFolderItOpened(t *testing.T) {
	d, outside := fixture(t), t.TempDir()
	for root, text := range map[string]string{
		filepath.Join(d.Root, "stable"): "inside",
		outside:                         "outside",
	} {
		if err := os.MkdirAll(filepath.Join(root, "nested"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "nested", "value.txt"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	w := New(d.Root + "-home")
	w.beforeTarget = func() {
		if err := errors.Join(os.Rename(filepath.Join(d.Root, "stable"), filepath.Join(d.Root, "opened")), os.Symlink(outside, filepath.Join(d.Root, "stable"))); err != nil {
			t.Fatal(err)
		}
	}
	request := clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "stable/nested/value.txt",
	}
	if out, err := w.Read(context.Background(), request); err != nil || out.Text != "inside" {
		t.Fatalf("%+v %v", out, err)
	}
	w.beforeTarget = nil
	out, err := w.Read(context.Background(), request)
	if out != nil {
		t.Fatal("read through a link out of the root")
	}
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
}

func TestReadRefusesAFileThatGainsAName(t *testing.T) {
	d := fixture(t)
	put(t, d, "note.md", []byte("text"))
	w := New(d.Root + "-home")
	w.afterRead = func() {
		if err := os.Link(filepath.Join(d.Root, "note.md"), filepath.Join(d.Root, "alias.md")); err != nil {
			t.Fatal(err)
		}
	}
	out, err := w.Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "note.md",
	})
	if out != nil {
		t.Fatal("disclosed a file with a second name")
	}
	expectCode(t, err, "WORKSPACE_RACE_DETECTED")
}
