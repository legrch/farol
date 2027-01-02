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
)

func fixture(t *testing.T) clientport.Descriptor {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	var info unix.Stat_t
	if err := unix.Lstat(root, &info); err != nil {
		t.Fatal(err)
	}
	return clientport.Descriptor{
		WorkspaceID: "fixture",
		Root:        root,
		ApprovedRoot: workspace.Root{
			Path:   root,
			Device: strconv.FormatUint(uint64(info.Dev), 10),
			Inode:  strconv.FormatUint(uint64(info.Ino), 10),
		},
	}
}

func put(t *testing.T, d clientport.Descriptor, name string, raw []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(d.Root, name), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func expectCode(t *testing.T, err error, code string) {
	t.Helper()
	var failure *domain.AuthorityFailure
	if !errors.As(err, &failure) || failure.Code != code || failure.Retry != "never" {
		t.Fatalf("want %s/never, got %v", code, err)
	}
}

func TestReadRawDigestAndBOM(t *testing.T) {
	d := fixture(t)
	raw := append([]byte{0xef, 0xbb, 0xbf}, []byte("# Brain\nПривет 🌊\n")...)
	put(t, d, "note.md", raw)
	out, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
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
	d := fixture(t)
	text := "a🌊bЖc"
	put(t, d, "note.md", []byte(text))
	w := New(d.Root + "-home")
	var built strings.Builder
	offset := uint64(0)
	for calls := 0; calls < 10; calls++ {
		out, err := w.Read(context.Background(), clientport.ReadRequest{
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
	out, err := w.Read(context.Background(), clientport.ReadRequest{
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
	out, err = w.Read(context.Background(), clientport.ReadRequest{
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
			d := fixture(t)
			put(t, d, "note.md", []byte("abcdefgh"))
			// A fixed initial mtime makes the native metadata change deterministic.
			initial := time.Unix(946684800, 0)
			if err := os.Chtimes(filepath.Join(d.Root, "note.md"), initial, initial); err != nil {
				t.Fatal(err)
			}
			w := New(d.Root + "-home")
			w.afterRead = func() { put(t, d, "note.md", []byte(change.text)) }
			out, err := w.Read(context.Background(), clientport.ReadRequest{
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
			expectCode(t, err, "WORKSPACE_RACE_DETECTED")
		})
	}
}

func TestReadRefusals(t *testing.T) {
	d := fixture(t)
	put(t, d, "denied.md", []byte("secret"))
	d.DeniedPaths = []string{"denied.md"}
	cases := []struct {
		name string
		raw  []byte
		code string
	}{{"invalid.md", []byte{0xff}, "WORKSPACE_NOT_TEXT"}, {"nul.md", []byte{'a', 0}, "WORKSPACE_NOT_TEXT"}, {"truncated.md", []byte{0xf0, 0x9f}, "WORKSPACE_NOT_TEXT"}, {"large.md", make([]byte, maxReadBytes+1), "WORKSPACE_FILE_TOO_LARGE"}}
	for _, c := range cases {
		put(t, d, c.name, c.raw)
		out, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
			Workspace:    d,
			RelativePath: c.name,
		})
		if out != nil {
			t.Fatal("failure disclosed response")
		}
		expectCode(t, err, c.code)
	}
	for _, path := range []string{"../escape", "/absolute", "a/../denied.md", "a\\b"} {
		_, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
			Workspace:    d,
			RelativePath: path,
		})
		expectCode(t, err, "WORKSPACE_INVALID_REQUEST")
	}
	_, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "denied.md",
	})
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	_, err = New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "missing.md",
	})
	expectCode(t, err, "WORKSPACE_NOT_FOUND")
	d.ExactFilePaths = []string{}
	_, err = New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "denied.md",
	})
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
}

func TestReadRootReplacementAndSnapshotRace(t *testing.T) {
	d := fixture(t)
	put(t, d, "note.md", []byte("before"))
	w := New(d.Root + "-home")
	w.afterRead = func() { put(t, d, "note.md", []byte("changed")) }
	out, err := w.Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "note.md",
	})
	if out != nil {
		t.Fatal("mixed snapshot disclosed")
	}
	expectCode(t, err, "WORKSPACE_RACE_DETECTED")
	moved := d.Root + "-retained"
	if err := os.Rename(d.Root, moved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(moved) })
	if err := os.Mkdir(d.Root, 0700); err != nil {
		t.Fatal(err)
	}
	put(t, d, "note.md", []byte("replacement"))
	// Path-bound approval (owner decision 2026-11-22): the folder now at the
	// approved path is the workspace; the stale saved pair no longer refuses.
	replaced, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "note.md",
	})
	if err != nil || replaced == nil || replaced.Text != "replacement" {
		t.Fatalf("folder at the approved path not read: %v", err)
	}
}

func TestReadCancellationAndNarrowedRoot(t *testing.T) {
	d := fixture(t)
	if err := os.Mkdir(filepath.Join(d.Root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	d.Root = filepath.Join(d.Root, "sub")
	put(t, d, "note.md", []byte("narrow"))
	if _, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "note.md",
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(d.Root+"-home").Read(ctx, clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "note.md",
	})
	expectCode(t, err, "WORKSPACE_REQUEST_CANCELLED")
}

func TestReadDigestCoversEveryByte(t *testing.T) {
	for name, raw := range map[string]string{
		"empty":       "",
		"only a mark": "\ufeff",
		"CRLF":        "first\r\nsecond\r\n",
		"largest":     strings.Repeat("a", maxReadBytes),
	} {
		t.Run(name, func(t *testing.T) {
			d := fixture(t)
			put(t, d, "note.md", []byte(raw))
			out, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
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
	d := fixture(t)
	w := New(d.Root + "-home")
	read := func(name string, offset uint64, length uint32) (*clientport.ReadResponse, error) {
		return w.Read(context.Background(), clientport.ReadRequest{
			Workspace:    d,
			RelativePath: name,
			Range: &workspace.Range{
				Offset: offset,
				Length: length,
			},
		})
	}
	text := strings.Repeat("line \u03bb \u2713 \U0001f600 status\n", 12000)
	put(t, d, "large.txt", []byte(text))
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
	put(t, d, "mark.txt", []byte("\ufeffab\ufeffcd"))
	for offset, want := range map[uint64]string{
		0: "ab\ufeffcd",
		5: "\ufeffcd",
	} {
		if out, err = read("mark.txt", offset, 16); err != nil || out.Text != want {
			t.Fatalf("%d: %+v %v", offset, out, err)
		}
	}

	put(t, d, "binary", []byte("a\x00b"))
	put(t, d, "cut.txt", []byte("ab\xc3"))
	put(t, d, ".env", []byte("synthetic"))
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
		expectCode(t, err, c.code)
	}
}
