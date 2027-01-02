package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLayout(t *testing.T) {
	src := `package demo

type pair struct{ First, Second int; Last string }
type reader interface{ Read() int }
var v = pair{First: 1, Second: 2, // second
 Last: "literal, text"}
var w = pair{First: 3, Second: 4 /* last, with comma */}
var empty = struct{}{}
var single = pair{First: 5}
var nested = pair{First: 6, Second: f(pair{First: 7, Second: 8})}
`
	root := fixture(t, map[string]string{"x.go": src})
	repair(t, root)
	got := read(t, root, "x.go")
	for _, want := range []string{"struct {\n\tFirst  int\n\tSecond int", "interface {\n\tRead() int", "First:  1,\n\tSecond: 2, // second", "Second: 4, /* last, with comma */", "struct{}{}", "pair{First: 5}", "f(pair{\n\t\tFirst:"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}

func TestTableRows(t *testing.T) {
	row := func(width int) string {
		const pattern = "\t{Name: \"\", OK: true},"
		return strings.Replace(pattern, "\"\"", "\""+strings.Repeat("x", width-len(pattern))+"\"", 1)
	}
	src := "package demo\n\nvar cases = []item{\n" + row(120) + "\n" + row(121) + "\n}\n"
	root := fixture(t, map[string]string{
		"x_test.go": src,
		"x.go":      src,
	})
	repair(t, root)
	got := read(t, root, "x_test.go")
	if !strings.Contains(got, row(120)) || strings.Count(got, "\n\t\tOK:") != 1 {
		t.Fatal(got)
	}
	if prod := read(t, root, "x.go"); strings.Count(prod, "\n\t\tOK:") != 2 {
		t.Fatal(prod)
	}
}

func fixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, src := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func read(t *testing.T, root, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func repair(t *testing.T, root string) {
	t.Helper()
	if err := run(root, true, io.Discard); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(root, false, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func TestCheck(t *testing.T) {
	const src = `package demo

type pair struct {
 First int; Second int
}
type reader interface {
 Read() int; Close()
}
var p = pair{First: 1, Second: 2}
`
	root := fixture(t, map[string]string{
		"x.go":                   src,
		"gen/bad.go":             "invalid",
		"_output/bad.go":         "invalid",
		"node_modules/bad.go":    "invalid",
		"nested/testdata/bad.go": "invalid",
	})
	var out bytes.Buffer
	if err := run(root, false, &out); err == nil {
		t.Fatal("check accepted fields on the same line")
	}
	const want = `x.go:4: put each struct field on its own line
x.go:7: put each interface method on its own line
x.go:9: put each named field on its own line
`
	if out.String() != want || read(t, root, "x.go") != src {
		t.Fatal(out.String())
	}
	repair(t, root)
}

func TestSharedAnonymousType(t *testing.T) {
	const src = `package demo

type signals struct {
 ready, done chan struct{}
 first, last struct{ Left, Right int }
}
`
	root := fixture(t, map[string]string{"signals.go": src})
	repair(t, root)
	got := read(t, root, "signals.go")
	if strings.Count(got, "chan struct{}") != 2 || strings.Count(got, "Left  int") != 2 || strings.Count(got, "Right int") != 2 {
		t.Fatal(got)
	}
}

func TestRepository(t *testing.T) {
	var out bytes.Buffer
	if err := run("../../..", false, &out); err != nil {
		t.Fatalf("%v\n%sRun go run ./tests/tooling/field-lines -write from the repository root.", err, out.String())
	}
}
