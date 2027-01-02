package filesystem

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/rootfixture"
)

func TestReadRawDigestAndBOM(t *testing.T) {
	d := rootfixture.Descriptor(t)
	raw := append([]byte{0xef, 0xbb, 0xbf}, []byte("# Brain\nПривет 🌊\n")...)
	rootfixture.Put(t, d, "note.md", raw)
	out, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "note.md",
	})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if out.Text != string(raw[3:]) || out.Bytes != uint64(len(raw)) || out.SHA256 != hex.EncodeToString(sum[:]) || out.Page != nil {
		t.Fatalf("wrong exact-byte result: %+v", out)
	}
}

func TestReadRangeWholeCharacters(t *testing.T) {
	d := rootfixture.Descriptor(t)
	text := "a🌊bЖc"
	rootfixture.Put(t, d, "note.md", []byte(text))
	w := New(d.Root + "-home")
	var built strings.Builder
	offset := uint64(0)
	for calls := 0; calls < 10; calls++ {
		out, err := w.Read(context.Background(), clientport.ReadParams{
			Workspace:    d,
			RelativePath: "note.md",
			Range: &workspace.Range{
				Offset: offset,
				Length: 4,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if out.SHA256 != "" || out.Page == nil {
			t.Fatal("window claimed full digest")
		}
		built.WriteString(out.Text)
		if out.Page.NextOffset == nil {
			break
		}
		if *out.Page.NextOffset <= offset {
			t.Fatal("window made no progress")
		}
		offset = *out.Page.NextOffset
	}
	if built.String() != text {
		t.Fatalf("got %q", built.String())
	}
	out, err := w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "note.md",
		Range: &workspace.Range{
			Offset: 2,
			Length: 4,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Text != "b" || out.Page.Offset != 5 || out.Bytes != 1 {
		t.Fatalf("unaligned result %+v", out)
	}
	out, err = w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "note.md",
		Range: &workspace.Range{
			Offset: 100,
			Length: 4,
		},
	})
	if err != nil || out.Page.NextOffset != nil || out.Text != "" {
		t.Fatalf("EOF: %+v %v", out, err)
	}
}

func TestReadRangeRejectsChangedSnapshot(t *testing.T) {
	for _, change := range []struct {
		name string
		text string
	}{
		{"same-size overwrite", "ABCDEFGH"},
		{"growth", "abcdefgh-more"},
		{"truncation", "abc"},
	} {
		t.Run(change.name, func(t *testing.T) {
			d := rootfixture.Descriptor(t)
			rootfixture.Put(t, d, "note.md", []byte("abcdefgh"))
			// A fixed initial mtime makes the native metadata change deterministic.
			initial := time.Unix(946684800, 0)
			if err := os.Chtimes(filepath.Join(d.Root, "note.md"), initial, initial); err != nil {
				t.Fatal(err)
			}
			w := New(d.Root + "-home")
			w.afterRead = func() { rootfixture.Put(t, d, "note.md", []byte(change.text)) }
			out, err := w.Read(context.Background(), clientport.ReadParams{
				Workspace:    d,
				RelativePath: "note.md",
				Range: &workspace.Range{
					Offset: 2,
					Length: 4,
				},
			})
			if out != nil {
				t.Fatalf("range disclosed a changed snapshot: %+v", out)
			}
			rootfixture.Code(t, err, "WORKSPACE_RACE_DETECTED")
		})
	}
}

func TestReadRefusals(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "denied.md", []byte("secret"))
	d.DeniedPaths = []string{"denied.md"}
	cases := []struct {
		name string
		raw  []byte
		code string
	}{{"invalid.md", []byte{0xff}, "WORKSPACE_NOT_TEXT"}, {"nul.md", []byte{'a', 0}, "WORKSPACE_NOT_TEXT"}, {"truncated.md", []byte{0xf0, 0x9f}, "WORKSPACE_NOT_TEXT"}, {"large.md", make([]byte, maxReadBytes+1), "WORKSPACE_FILE_TOO_LARGE"}}
	for _, c := range cases {
		rootfixture.Put(t, d, c.name, c.raw)
		out, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
			Workspace:    d,
			RelativePath: c.name,
		})
		if out != nil {
			t.Fatal("failure disclosed response")
		}
		rootfixture.Code(t, err, c.code)
	}
	for _, path := range []string{"../escape", "/absolute", "a/../denied.md", "a\\b"} {
		_, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
			Workspace:    d,
			RelativePath: path,
		})
		rootfixture.Code(t, err, "WORKSPACE_INVALID_REQUEST")
	}
	_, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "denied.md",
	})
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	_, err = New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "missing.md",
	})
	rootfixture.Code(t, err, "WORKSPACE_NOT_FOUND")
	d.ExactFilePaths = []string{}
	_, err = New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "denied.md",
	})
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
}

func TestReadRootReplacementAndSnapshotRace(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "note.md", []byte("before"))
	w := New(d.Root + "-home")
	w.afterRead = func() { rootfixture.Put(t, d, "note.md", []byte("changed")) }
	out, err := w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "note.md",
	})
	if out != nil {
		t.Fatal("mixed snapshot disclosed")
	}
	rootfixture.Code(t, err, "WORKSPACE_RACE_DETECTED")
	moved := d.Root + "-retained"
	if err := os.Rename(d.Root, moved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(moved) })
	if err := os.Mkdir(d.Root, 0700); err != nil {
		t.Fatal(err)
	}
	rootfixture.Put(t, d, "note.md", []byte("replacement"))
	// Path-bound approval (owner decision 2026-11-22): the folder now at the
	// approved path is the workspace; the stale saved pair no longer refuses.
	replaced, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "note.md",
	})
	if err != nil || replaced == nil || replaced.Text != "replacement" {
		t.Fatalf("folder at the approved path not read: %v", err)
	}
}

func TestReadCancellationAndNarrowedRoot(t *testing.T) {
	d := rootfixture.Descriptor(t)
	if err := os.Mkdir(filepath.Join(d.Root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	d.Root = filepath.Join(d.Root, "sub")
	rootfixture.Put(t, d, "note.md", []byte("narrow"))
	if _, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "note.md",
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(d.Root+"-home").Read(ctx, clientport.ReadParams{
		Workspace:    d,
		RelativePath: "note.md",
	})
	rootfixture.Code(t, err, "WORKSPACE_REQUEST_CANCELLED")
}

func TestReadDigestCoversEveryByte(t *testing.T) {
	for name, raw := range map[string]string{
		"empty":       "",
		"only a mark": "\ufeff",
		"CRLF":        "first\r\nsecond\r\n",
		"largest":     strings.Repeat("a", maxReadBytes),
	} {
		t.Run(name, func(t *testing.T) {
			d := rootfixture.Descriptor(t)
			rootfixture.Put(t, d, "note.md", []byte(raw))
			out, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
				Workspace:    d,
				RelativePath: "note.md",
			})
			if err != nil || out.Text != strings.TrimPrefix(raw, "\ufeff") || out.Bytes != uint64(len(raw)) || out.SHA256 != digest.Of([]byte(raw)) {
				t.Fatalf("%d bytes, digest %q, %v", len(raw), out.SHA256, err)
			}
		})
	}
}

// A window reads on where a whole read is refused, by the same rules.
func TestReadRangeOfALargeFile(t *testing.T) {
	d := rootfixture.Descriptor(t)
	w := New(d.Root + "-home")
	read := func(name string, offset uint64, length uint32) (*clientport.ReadResult, error) {
		return w.Read(context.Background(), clientport.ReadParams{
			Workspace:    d,
			RelativePath: name,
			Range: &workspace.Range{
				Offset: offset,
				Length: length,
			},
		})
	}
	text := strings.Repeat("line \u03bb \u2713 \U0001f600 status\n", 12000)
	rootfixture.Put(t, d, "large.txt", []byte(text))
	if len(text) <= maxReadBytes {
		t.Fatal("not large", len(text))
	}
	var built strings.Builder
	for offset := uint64(0); ; {
		out, err := read("large.txt", offset, 65536)
		if err != nil || out.Page.Offset != offset || out.Page.Size != uint64(len(text)) || out.Bytes > 65536 || out.FileSHA256 != digest.Of([]byte(text)) {
			t.Fatalf("window at %d: %v", offset, err)
		}
		built.WriteString(out.Text)
		if out.Page.NextOffset == nil {
			break
		}
		if *out.Page.NextOffset <= offset {
			t.Fatal("no progress at", offset)
		}
		offset = *out.Page.NextOffset
	}
	if built.String() != text {
		t.Fatal("windows do not make the file")
	}

	// Only the tail of a sparse file holds text. Its digest is not claimed.
	const at = 64<<20 + 100
	const tail = "a line far past the largest file that can be edited\n"
	file, err := os.Create(filepath.Join(d.Root, "huge.log"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteAt([]byte(tail), at)
	if err := errors.Join(err, file.Close()); err != nil {
		t.Fatal(err)
	}
	out, err := read("huge.log", at, 16)
	if err != nil || out.Text != tail[:16] || out.Page.NextOffset == nil || *out.Page.NextOffset != at+16 || out.SHA256 != "" || out.FileSHA256 != "" {
		t.Fatalf("%+v %v", out, err)
	}
	if out, err = read("huge.log", at+16, maxReadBytes); err != nil || out.Text != tail[16:] || out.Page.NextOffset != nil {
		t.Fatalf("%+v %v", out, err)
	}

	// A mark is one only at the start of the file.
	rootfixture.Put(t, d, "mark.txt", []byte("\ufeffab\ufeffcd"))
	for offset, want := range map[uint64]string{
		0: "ab\ufeffcd",
		5: "\ufeffcd",
	} {
		if out, err = read("mark.txt", offset, 16); err != nil || out.Text != want {
			t.Fatalf("%d: %+v %v", offset, out, err)
		}
	}

	rootfixture.Put(t, d, "binary", []byte("a\x00b"))
	rootfixture.Put(t, d, "cut.txt", []byte("ab\xc3"))
	rootfixture.Put(t, d, ".env", []byte("synthetic"))
	for _, c := range []struct {
		name   string
		code   string
		offset uint64
		length uint32
	}{
		{"binary", "WORKSPACE_NOT_TEXT", 0, 16},
		{"cut.txt", "WORKSPACE_NOT_TEXT", 0, 16},
		{".env", "WORKSPACE_PATH_REFUSED", 0, 16},
		{"large.txt", "WORKSPACE_INVALID_REQUEST", 0, 0},
		{"large.txt", "WORKSPACE_INVALID_REQUEST", 0, 3},
		{"large.txt", "WORKSPACE_INVALID_REQUEST", 0, maxReadBytes + 1},
		{"large.txt", "WORKSPACE_INVALID_REQUEST", 1 << 53, 16},
	} {
		out, err := read(c.name, c.offset, c.length)
		if out != nil {
			t.Fatal("disclosed", c.name, c.offset, c.length)
		}
		rootfixture.Code(t, err, c.code)
	}
}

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
			d := rootfixture.Descriptor(t)
			rootfixture.Put(t, d, "original.md", []byte("disposable"))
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
			out, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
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

func TestReadRejectsLinksAndFIFO(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "note.md", []byte("note"))
	if err := os.Symlink("note.md", filepath.Join(d.Root, "link.md")); err != nil {
		t.Fatal(err)
	}
	_, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "link.md",
	})
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	if err := os.Link(filepath.Join(d.Root, "note.md"), filepath.Join(d.Root, "hard.md")); err != nil {
		t.Fatal(err)
	}
	_, err = New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "hard.md",
	})
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	if err := unix.Mkfifo(filepath.Join(d.Root, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "fifo",
	})
	rootfixture.Code(t, err, "WORKSPACE_NOT_A_FILE")
}

// The folder a read opened stays the one it reads: a link put at its name leads
// nowhere, and the file it names outside the root is not told.
func TestReadStaysInTheFolderItOpened(t *testing.T) {
	d, outside := rootfixture.Descriptor(t), t.TempDir()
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
	request := clientport.ReadParams{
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
	rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
}

func TestReadRefusesAFileThatGainsAName(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "note.md", []byte("text"))
	w := New(d.Root + "-home")
	w.afterRead = func() {
		if err := os.Link(filepath.Join(d.Root, "note.md"), filepath.Join(d.Root, "alias.md")); err != nil {
			t.Fatal(err)
		}
	}
	out, err := w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "note.md",
	})
	if out != nil {
		t.Fatal("disclosed a file with a second name")
	}
	rootfixture.Code(t, err, "WORKSPACE_RACE_DETECTED")
}

func TestNativeRootBoundaryRejectsFilesystemRootBeforeDisclosure(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*clientport.Descriptor)
	}{
		{"selected root", func(d *clientport.Descriptor) { d.Root, d.ApprovedRoot.Path = "/", "/" }},
		{"approved ancestor", func(d *clientport.Descriptor) { d.ApprovedRoot.Path = "/" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := rootfixture.Descriptor(t)
			rootfixture.Put(t, d, "note.md", []byte("disposable"))
			home := d.Root + "-home"
			test.change(&d)
			w := New(home)
			w.afterRead = func() { t.Fatal("unsupported root reached native disclosure") }
			read, err := w.Read(context.Background(), clientport.ReadParams{
				Workspace:    d,
				RelativePath: "note.md",
			})
			if read != nil {
				t.Fatal("unsupported native root disclosed a read response")
			}
			rootfixture.Code(t, err, "WORKSPACE_INVALID_REQUEST")
			listed, err := w.List(context.Background(), clientport.ListParams{
				Workspace:    d,
				RelativePath: ".",
			})
			if listed != nil {
				t.Fatal("unsupported native root disclosed a list response")
			}
			rootfixture.Code(t, err, "WORKSPACE_INVALID_REQUEST")
		})
	}
}

func TestReadRechecksNamedRootAfterNativeYield(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "note.md", []byte("before"))
	w := New(d.Root + "-home")
	moved := d.Root + "-retained"
	t.Cleanup(func() { os.RemoveAll(moved) })
	w.afterRead = func() {
		if err := os.Rename(d.Root, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(d.Root, 0700); err != nil {
			t.Fatal(err)
		}
	}
	out, err := w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "note.md",
	})
	if out != nil {
		t.Fatal("stale root disclosed")
	}
	rootfixture.Code(t, err, "WORKSPACE_ROOT_CHANGED")
}

func TestReadReportsLiveRootWitness(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "note.md", []byte("text"))
	live := d.ApprovedRoot
	d.ApprovedRoot.Device, d.ApprovedRoot.Inode = "1", "1"
	out, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "note.md",
	})
	if err != nil || out == nil || out.Physical != live || out.ApprovedPhysical != live {
		t.Fatalf("read witness missing or stale: %+v %v", out, err)
	}
}

// A missing file read from a temporarily swapped tree must not be reported as
// missing from the approved tree: the root recheck runs on negative results.
func TestReadMissingFromSwappedTreeReportsRootChange(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "AGENTS.md", []byte("rules"))
	original, swapped := d.Root+"-original", d.Root+"-swapped"
	t.Cleanup(func() { _ = os.RemoveAll(original); _ = os.RemoveAll(swapped) })
	// Tree B (empty) sits at the path when the read opens its root ...
	if err := os.Rename(d.Root, original); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(d.Root, 0700); err != nil {
		t.Fatal(err)
	}
	w := New(d.Root + "-home")
	// ... and the approved tree A is back before the read reports.
	w.beforeTarget = func() {
		if err := os.Rename(d.Root, swapped); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(original, d.Root); err != nil {
			t.Fatal(err)
		}
	}
	out, err := w.Read(context.Background(), clientport.ReadParams{
		Workspace:    d,
		RelativePath: "AGENTS.md",
	})
	if out != nil {
		t.Fatal("swapped tree disclosed")
	}
	rootfixture.Code(t, err, "WORKSPACE_ROOT_CHANGED")
}

// foreignOwnedRoot describes /usr, a directory the current user does not own on
// any supported host. It is unavailable to a process that runs as root.
func foreignOwnedRoot(t *testing.T) clientport.Descriptor {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("running as root: no system directory is foreign-owned")
	}
	var info unix.Stat_t
	if err := unix.Lstat("/usr", &info); err != nil || info.Uid == uint32(os.Getuid()) || info.Mode&unix.S_IFMT != unix.S_IFDIR {
		t.Skip("/usr is not a foreign-owned directory on this host")
	}
	return clientport.Descriptor{
		WorkspaceID: "foreign",
		Root:        "/usr",
		ApprovedRoot: workspace.Root{
			Path:   "/usr",
			Device: strconv.FormatUint(uint64(info.Dev), 10),
			Inode:  strconv.FormatUint(info.Ino, 10),
		},
	}
}

// A request names the approved folder it is inside, with its identity.
func TestReadersRefuseARootWithoutItsApproval(t *testing.T) {
	for name, change := range map[string]func(*clientport.Descriptor){
		"no approved folder":       func(d *clientport.Descriptor) { d.ApprovedRoot = workspace.Root{} },
		"no identity":              func(d *clientport.Descriptor) { d.ApprovedRoot.Device, d.ApprovedRoot.Inode = "", "" },
		"root above the approved":  func(d *clientport.Descriptor) { d.Root = filepath.Dir(d.Root) },
		"root beside the approved": func(d *clientport.Descriptor) { d.ApprovedRoot.Path += "-other" },
	} {
		t.Run(name, func(t *testing.T) {
			d := rootfixture.Descriptor(t)
			rootfixture.Put(t, d, "note.md", []byte("text"))
			change(&d)
			w := New("/synthetic-home")
			read, err := w.Read(context.Background(), clientport.ReadParams{
				Workspace:    d,
				RelativePath: "note.md",
			})
			rootfixture.Code(t, err, "WORKSPACE_INVALID_REQUEST")
			listed, err := w.List(context.Background(), clientport.ListParams{
				Workspace:    d,
				RelativePath: ".",
			})
			rootfixture.Code(t, err, "WORKSPACE_INVALID_REQUEST")
			found, err := w.Search(context.Background(), clientport.SearchParams{
				Workspace:    d,
				RelativePath: ".",
				Pattern:      "text",
			})
			rootfixture.Code(t, err, "WORKSPACE_INVALID_REQUEST")
			if read != nil || listed != nil || found != nil {
				t.Fatal("disclosed", read, listed, found)
			}
		})
	}
}
