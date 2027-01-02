//go:build darwin || linux

package probe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func temporary(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestPinFollowsOneNameToItsBytes(t *testing.T) {
	root := temporary(t)
	target, name := filepath.Join(root, "codex-1"), filepath.Join(root, "codex")
	must(t, os.WriteFile(target, []byte("bytes"), 0o700))
	must(t, os.Symlink(target, name))
	sum := sha256.Sum256([]byte("bytes"))
	got, err := pin(context.Background(), name)
	if err != nil || got.path != target || got.sha256 != hex.EncodeToString(sum[:]) {
		t.Fatal(got, err)
	}
	must(t, os.WriteFile(target, []byte("other"), 0o700))
	if again, err := pin(context.Background(), name); err != nil || again == got {
		t.Error("other bytes are the same executable: ", err)
	}
}

func TestPinRefusesWhatAnotherMayChange(t *testing.T) {
	root := temporary(t)
	at := func(name string) string { return filepath.Join(root, name) }
	file := func(name string, mode os.FileMode) string {
		must(t, os.WriteFile(at(name), []byte("bytes"), 0o700))
		must(t, os.Chmod(at(name), mode))
		return at(name)
	}
	must(t, os.Mkdir(at("directory"), 0o700))
	must(t, os.Symlink(at("nothing"), at("dangling")))
	must(t, unix.Mkfifo(at("pipe"), 0o700))
	must(t, os.WriteFile(at("empty"), nil, 0o700))
	for name, want := range map[string]string{
		"relative":           codex.SelectionInvalid,
		"/a\x00b":            codex.SelectionInvalid,
		"":                   codex.SelectionInvalid,
		file("group", 0o770): codex.ExecutableUnsafe,
		file("world", 0o707): codex.ExecutableUnsafe,
		file("data", 0o600):  codex.ExecutableUnsafe,
		at("directory"):      codex.ExecutableUnsafe,
		at("dangling"):       codex.ExecutableUnsafe,
		at("nothing"):        codex.ExecutableUnsafe,
		at("pipe"):           codex.ExecutableUnsafe,
		at("empty"):          codex.ExecutableUnsafe,
	} {
		if _, err := pin(context.Background(), name); code(err) != want {
			t.Errorf("%q answered %v", name, err)
		}
	}
	if _, err := pin(context.Background(), file("private", 0o755)); err != nil {
		t.Error("an ordinary executable: ", err)
	}
}

func TestSchemaFilesAreReadOnlyWhereTheyWereWritten(t *testing.T) {
	root := filepath.Join(temporary(t), "schema")
	must(t, os.MkdirAll(filepath.Join(root, "v2"), 0o700))
	put := func(name, text string) { must(t, os.WriteFile(filepath.Join(root, name), []byte(text), 0o600)) }
	put("good.json", `{"a":1}`)
	put("list.json", `[]`)
	put("text.json", `{a`)
	put("empty.json", ``)
	put("large.json", `{"a":"`+strings.Repeat("x", maximumSchema)+`"}`)
	put("one.json", `{}`)
	must(t, os.Link(filepath.Join(root, "one.json"), filepath.Join(root, "two.json")))
	must(t, os.Symlink("good.json", filepath.Join(root, "link.json")))
	must(t, os.Symlink("v2", filepath.Join(root, "v3")))
	put("v2/good.json", `{}`)
	for name, want := range map[string]string{
		"good.json":    "",
		"v2/good.json": "",
		"list.json":    codex.SchemaInvalid,
		"text.json":    codex.SchemaInvalid,
		"empty.json":   codex.SchemaUnsafe,
		"large.json":   codex.SchemaUnsafe,
		"one.json":     codex.SchemaUnsafe,
		"link.json":    codex.SchemaUnsafe,
		"v3/good.json": codex.SchemaUnsafe,
		"nothing.json": codex.SchemaUnsafe,
		"v2":           codex.SchemaUnsafe,
	} {
		if _, err := within(root)(name); code(err) != want {
			t.Errorf("%s answered %v", name, err)
		}
	}
	if _, err := within("schema")("good.json"); code(err) != codex.SchemaUnsafe {
		t.Error("a relative root: ", err)
	}
}
