package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	repo  = "example.test/x/repos/note"
	note  = "example.test/x/domain/note"
	title = "example.test/x/domain/title"
)

func TestRun(t *testing.T) {
	files := map[string]string{
		"go.mod":               "module example.test/x\n",
		"domain/note/note.go":  "package note\n\ntype ID string\n",
		"domain/title/note.go": "package title\n\ntype Title string\n",
		"repos/note/note.go":   "package note\n\ntype Repo struct{}\n",
		"use/use.go": `package use

import (
	domainnote "example.test/x/domain/note"
	heading "example.test/x/domain/title"
	"example.test/x/repos/note"
)

// The comment keeps domainnote.ID.
type pair struct {
	noterepo int
	stored   note.Repo
	id       domainnote.ID
}

func (p pair) read(id domainnote.ID) (note.Repo, heading.Title) {
	heading := struct{ Title string }{}
	_ = heading.Title
	return p.stored, ""
}
`,
		"taken/taken.go": `package taken

import "example.test/x/repos/note"

func read() note.Repo {
	noterepo := note.Repo{}
	return noterepo
}
`,
		"sibling/import.go":  "package sibling\n\nimport \"example.test/x/repos/note\"\n\nvar _ note.Repo\n",
		"sibling/declare.go": "package sibling\n\nfunc noterepo() {}\n",
		"held/held.go": `package held

import (
	domainnote "example.test/x/domain/note"
	"example.test/x/repos/note"
)

var (
	_ domainnote.ID
	_ note.Repo
)
`,
		"dotted/dotted.go": `package dotted

import . "example.test/x/domain/note"

var _ ID
`,
		"twice/twice.go": `package twice

import (
	"example.test/x/domain/note"
	domainnote "example.test/x/domain/note"
)

var (
	_ note.ID
	_ domainnote.ID
)
`,
	}
	root := t.TempDir()
	for name, source := range files {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	list := strings.Join([]string{
		"REPORT GO_IMPORT_NAME use/use.go: imports " + note + " as domainnote; its name is note",
		"REPORT GO_IMPORT_NAME use/use.go: imports " + repo + " as note; its name is noterepo",
		"REPORT GO_IMPORT_NAME use/use.go: imports " + title + " as heading; its name is title",
		"REPORT GO_IMPORT_NAME taken/taken.go: imports " + repo + " as note; its name is noterepo",
		"REPORT GO_IMPORT_NAME sibling/import.go: imports " + repo + " as note; its name is noterepo",
		"REPORT GO_IMPORT_NAME held/held.go: imports " + repo + " as note; its name is domainnote",
		"REPORT GO_IMPORT_NAME dotted/dotted.go: imports " + note + " as .; its name is note",
		"GO_IMPORT_NAME twice/twice.go: imports " + note + " with the alias domainnote; its name is note without an alias",
	}, "\n")
	var out strings.Builder
	if err := run(root, list, &out); err != nil {
		t.Fatal(err)
	}
	report := `SKIP dotted/dotted.go: example.test/x/domain/note is imported with a dot, and its uses carry no name
SKIP held/held.go: the name domainnote is held by the import of example.test/x/domain/note
SKIP sibling/import.go: noterepo is declared at declare.go:3
SKIP taken/taken.go: noterepo is declared at taken.go:6
2 files renamed, 4 skipped; alias not needed 3, suffix wrong 0, missing suffix 1
`
	if out.String() != report {
		t.Errorf("report:\n%s", out.String())
	}
	want := map[string]string{
		// The field noterepo takes nothing, and the local heading stays.
		"use/use.go": `package use

import (
	"example.test/x/domain/note"
	"example.test/x/domain/title"
	noterepo "example.test/x/repos/note"
)

// The comment keeps domainnote.ID.
type pair struct {
	noterepo int
	stored   noterepo.Repo
	id       note.ID
}

func (p pair) read(id note.ID) (noterepo.Repo, title.Title) {
	heading := struct{ Title string }{}
	_ = heading.Title
	return p.stored, ""
}
`,
		"twice/twice.go": `package twice

import (
	"example.test/x/domain/note"
)

var (
	_ note.ID
	_ note.ID
)
`,
		"taken/taken.go":    files["taken/taken.go"],
		"sibling/import.go": files["sibling/import.go"],
		"held/held.go":      files["held/held.go"],
		"dotted/dotted.go":  files["dotted/dotted.go"],
	}
	for name, source := range want {
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != source {
			t.Errorf("%s:\n%s", name, got)
		}
	}
}
