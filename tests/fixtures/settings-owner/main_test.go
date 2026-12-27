package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestOneChangeIsMadeOverTheSavedFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.json")
	ask := func(input string) string {
		t.Helper()
		var output bytes.Buffer
		if err := serve(context.Background(), []string{root}, strings.NewReader(input), &output); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(output.String())
	}
	rename := `{"kind":"rename","now":"2026-12-23T00:00:00.000Z","input":"{\"name\":\"Study\"}"`
	// Nothing is saved over a file that is not there.
	if got := ask(rename + `}`); !strings.Contains(got, `"refused"`) {
		t.Fatal(got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	first, err := document.Default("00000000-0000-4000-8000-0000000000c1")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, document.Compact(first), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ask(rename + `}`); got != `{"status":"done"}` {
		t.Fatal(got)
	}
	saved, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(saved, []byte(`"Study"`)) {
		t.Fatal(string(saved), err)
	}
	for _, input := range []string{rename + `,"revision":99}`, `{"kind":"forget","input":"{}"}`, `{"kind":"codexRoute","input":"{}"}`} {
		if got := ask(input); !strings.Contains(got, `"refused"`) {
			t.Fatal(input, got)
		}
	}
	if err := serve(context.Background(), nil, strings.NewReader(rename+`}`), &bytes.Buffer{}); err == nil {
		t.Fatal("no state folder")
	}
}
