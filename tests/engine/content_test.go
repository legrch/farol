//go:build darwin || linux

package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// editCode sends an edit under an operation of its own and returns the code it
// failed with, empty when the edit was applied.
func editCode(t *testing.T, c *connector, request wire.ComputerConnectorEdit) string {
	t.Helper()
	response := data[wire.ComputerConnectorMutationResponse](t, "ComputerConnectorMutationResponse",
		c.ok("computer.workspace.edit", request, "content-"+request.CallId))
	return failedWith(t, response)
}

func failedWith(t *testing.T, response wire.ComputerConnectorMutationResponse) string {
	t.Helper()
	if response.Phase == "completed" && response.Failure == nil {
		return ""
	}
	if response.Phase != "failed" || response.Failure == nil {
		t.Fatalf("answer: %+v", response)
	}
	return response.Failure.Code
}

// window is one read of a byte window, with the members an answer may carry
// about the whole file.
func window(t *testing.T, c *connector, name string) (out struct {
	Text       string `json:"text"`
	SHA256     string `json:"sha256"`
	FileSHA256 string `json:"fileSha256"`
}) {
	t.Helper()
	outcome := c.ok("computer.workspace.read", c.target(map[string]any{
		"workspaceId":  c.folder,
		"relativePath": name,
		"range": map[string]any{
			"offset": "0",
			"length": 64,
		},
	}), "")
	must(t, json.Unmarshal(outcome.Data, &out))
	return out
}

// An edit changes the bytes it names and keeps every other one: line ends, a
// byte-order mark and a missing last newline. What it cannot apply exactly, or
// cannot read as text, it leaves alone and says why.
func TestAnEditKeepsTheBytesItWasNotAskedToChange(t *testing.T) {
	t.Parallel()
	const mark = "\ufeff"
	_, _, c, file := writing(t)
	for i, row := range []struct {
		name   string
		before string
		edits  []string // old, new, and so on
		code   string
		after  string // of an applied edit
	}{
		{"an empty file", "", []string{"a", "b"}, "WORKSPACE_EDIT_NO_MATCH", ""},
		{"no final newline", "one\ntwo", []string{"two", "three"}, "", "one\nthree"},
		{"no final newline after CRLF", "one\r\ntwo", []string{"two", "two\nthree"}, "", "one\r\ntwo\r\nthree"},
		{"CRLF, asked with LF", "a\r\nb\r\nc\r\n", []string{"a\nb\n", "a\nB\nnew\n"}, "", "a\r\nB\r\nnew\r\nc\r\n"},
		{"mixed ends take the first line's", "a\r\nb\nc\r\n", []string{"a\nb\nc", "x\ny\nz"}, "", "x\r\ny\r\nz\r\n"},
		{"carriage returns alone", "a\rb\r", []string{"a\nb", "x"}, "WORKSPACE_EDIT_NO_MATCH", ""},
		{"a byte-order mark", mark + "name\r\n1\r\n", []string{"name", "id"}, "", mark + "id\r\n1\r\n"},
		{"bytes that are not UTF-8", "caf\xe9\n", []string{"caf", "tea"}, "WORKSPACE_NOT_TEXT", ""},
		{"a NUL byte", "a\x00b\n", []string{"b", "c"}, "WORKSPACE_NOT_TEXT", ""},
		{"UTF-16LE without a mark", "a\x00b\x00", []string{"b", "cc"}, "WORKSPACE_NOT_TEXT", ""},
		{"UTF-16LE with a mark", "\xff\xfea\x00b\x00", []string{"b", "cc"}, "WORKSPACE_NOT_TEXT", ""},
		{"UTF-16BE without a mark", "\x00a\x00b", []string{"b", "cc"}, "WORKSPACE_NOT_TEXT", ""},
		{"UTF-16BE with a mark", "\xfe\xff\x00a\x00b", []string{"b", "cc"}, "WORKSPACE_NOT_TEXT", ""},
		{"text that occurs twice", "x = 1\nx = 1\n", []string{"x = 1", "x = 2"}, "WORKSPACE_EDIT_NOT_UNIQUE", ""},
		{"occurrences that overlap", "aaa\n", []string{"aa", "b"}, "WORKSPACE_EDIT_NOT_UNIQUE", ""},
		{"text that is absent", "a\n", []string{"b", "c"}, "WORKSPACE_EDIT_NO_MATCH", ""},
		{"the second of two absent", "abcdef\n", []string{"abc", "1", "zz", "2"}, "WORKSPACE_EDIT_NO_MATCH", ""},
		{"two edits that overlap", "abcdef\n", []string{"abc", "1", "cde", "2"}, "WORKSPACE_EDIT_OVERLAP", ""},
	} {
		must(t, os.WriteFile(file, []byte(row.before), 0600))
		request := c.edit("status.txt", digest(row.before), row.edits[0], row.edits[1])
		for n := 2; n+1 < len(row.edits); n += 2 {
			request.Edits = append(request.Edits, wire.ComputerTextEdit{
				OldText: row.edits[n],
				NewText: row.edits[n+1],
			})
		}
		want := row.before
		if row.code == "" {
			want = row.after
		}
		code := editCode(t, c, request)
		got, err := os.ReadFile(file)
		must(t, err)
		if code != row.code || string(got) != want {
			t.Errorf("row %d, %s: %q and %q, want %q and %q", i, row.name, code, got, row.code, want)
		}
	}
	// A file that changed since it was read is the owner's.
	must(t, os.WriteFile(file, []byte("v2\n"), 0600))
	if code := editCode(t, c, c.edit("status.txt", digest("v1\n"), "v2", "v3")); code != "WORKSPACE_MUTATION_CONFLICT" {
		t.Errorf("a changed file: %q", code)
	}
	content(t, file, "v2\n")
}

// A window names the digest of the whole file, so that a file too large to
// read whole can still be edited. A file too large to edit has none.
func TestAWindowNamesTheDigestOfTheWholeFile(t *testing.T) {
	t.Parallel()
	_, _, c, file := writing(t)
	large := "HEAD\n" + strings.Repeat("0123456789abcde\n", 64<<10) // 1 MiB
	must(t, os.WriteFile(file, []byte(large), 0600))
	part := window(t, c, "status.txt")
	if part.FileSHA256 != digest(large) || part.SHA256 != "" || !strings.HasPrefix(part.Text, "HEAD\n") {
		t.Fatalf("window: whole-file %q, of the window %q", part.FileSHA256, part.SHA256)
	}
	if code := editCode(t, c, c.edit("status.txt", part.FileSHA256, "HEAD", "TAIL")); code != "" {
		t.Fatalf("the edit by the window's digest: %q", code)
	}
	content(t, file, "TAIL"+large[4:])

	limit := strings.Repeat("x", 8<<20)
	must(t, os.WriteFile(file, []byte(limit), 0600))
	if part := window(t, c, "status.txt"); part.FileSHA256 != digest(limit) {
		t.Fatalf("at the edit limit: %q", part.FileSHA256)
	}
	must(t, os.WriteFile(file, []byte(limit+"x"), 0600))
	if part := window(t, c, "status.txt"); part.FileSHA256 != "" {
		t.Fatalf("over the edit limit: %q", part.FileSHA256)
	}
	// A whole read keeps the one name for the bytes it showed.
	must(t, os.WriteFile(file, []byte("small\n"), 0600))
	if whole := c.read("status.txt"); whole.Sha256 != digest("small\n") {
		t.Fatalf("whole read: %+v", whole)
	}
}

// Eight edits of one version of a file: one is applied, and the others are told
// that the file is no longer what they read.
func TestOneOfTheEditsOfOneVersionIsApplied(t *testing.T) {
	t.Parallel()
	_, _, c, file := writing(t)
	var sent []string
	for i := range 8 {
		sent = append(sent, c.start("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", fmt.Sprint("by ", i)), fmt.Sprint("race-", i)))
	}
	applied := -1
	for i, id := range sent {
		code := failedWith(t, data[wire.ComputerConnectorMutationResponse](t, "ComputerConnectorMutationResponse", c.outcome(id)))
		switch {
		case code == "" && applied < 0:
			applied = i
		case code != "WORKSPACE_MUTATION_CONFLICT":
			t.Fatalf("edit %d: %q after %d was applied", i, code, applied)
		}
	}
	content(t, file, fmt.Sprintf("status = by %d\n", applied))
}

// Nothing is changed through a link, a second name or Git's own directory. A
// generated file that Git ignores is an ordinary file.
func TestAnEditStaysWithTheOneFileItNames(t *testing.T) {
	t.Parallel()
	fx, _, c, _ := writing(t)
	outside := filepath.Join(t.TempDir(), "in")
	must(t, os.WriteFile(outside, []byte("in\n"), 0600))
	fx.write(t, "workspace/.gitignore", "build/\n")
	generated := fx.write(t, "workspace/build/out.js", "in\n")
	hook := fx.write(t, "workspace/.git/hooks/pre-commit", "in\n")
	must(t, os.Symlink(filepath.Dir(outside), filepath.Join(fx.workspace, "folder")))
	must(t, os.Symlink(outside, filepath.Join(fx.workspace, "leaf")))
	hard := fx.write(t, "workspace/hard", "in\n")
	must(t, os.Link(hard, filepath.Join(fx.workspace, "harder")))
	for name, row := range map[string]struct {
		path string
		code string
		on   string
		want string
	}{
		"an ignored file":   {"build/out.js", "", generated, "out\n"},
		"a Git hook":        {".git/hooks/pre-commit", "WORKSPACE_PATH_REFUSED", hook, "in\n"},
		"a folder's link":   {"folder/in", "WORKSPACE_PATH_REFUSED", outside, "in\n"},
		"a file's link":     {"leaf", "WORKSPACE_PATH_REFUSED", outside, "in\n"},
		"a file of 2 names": {"hard", "WORKSPACE_PATH_REFUSED", hard, "in\n"},
	} {
		if code := editCode(t, c, c.edit(row.path, digest("in\n"), "in", "out")); code != row.code {
			t.Errorf("%s: %q, want %q", name, code, row.code)
		}
		content(t, row.on, row.want)
	}
}

// On Linux another spelling of a name, in case or in Unicode form, is another
// name. A macOS volume folds both and decides this itself.
func TestAnotherSpellingIsAnotherFile(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the volume decides which spellings are one name")
	}
	fx, _, c, _ := writing(t)
	composed := fx.write(t, "workspace/Caf\u00e9.txt", "a\n")
	for _, other := range []string{"caf\u00e9.txt", "Cafe\u0301.txt"} {
		if code := editCode(t, c, c.edit(other, digest("a\n"), "a", "b")); code != "WORKSPACE_NOT_FOUND" {
			t.Errorf("%q: %q", other, code)
		}
	}
	content(t, composed, "a\n")
}
