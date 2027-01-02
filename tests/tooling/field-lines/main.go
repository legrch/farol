// Command field-lines checks the layout of Go fields, methods and keyed literals.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func main() {
	write := flag.Bool("write", false, "put each field on its own line")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(".", *write, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(root string, write bool, out io.Writer) error {
	count := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case "gen", "_output", "node_modules", "testdata", ".git":
				return filepath.SkipDir
			}
			// Another checkout inside this one has its own owner. Git never tracks
			// an entry of this name, so no source of this repository hides behind it.
			if path != root {
				if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
					return filepath.SkipDir
				} else if !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, rel, data, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		s := source{
			rel:  rel,
			data: data,
			file: file,
			set:  set,
		}
		edits := s.changes(func(pos token.Pos, what string) {
			count++
			fmt.Fprintf(out, "%s:%d: %s\n", rel, set.File(pos).Line(pos), what)
		})
		if len(edits) == 0 || !write {
			return nil
		}
		fixed, err := s.layout(edits)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		return os.WriteFile(path, fixed, 0644)
	})
	if err != nil {
		return err
	}
	if count > 0 && !write {
		return fmt.Errorf("%d field layout violations", count)
	}
	return nil
}

type edit struct {
	start int
	end   int
	text  string
}

func apply(data []byte, edits []edit) []byte {
	slices.SortStableFunc(edits, func(a, b edit) int { return a.start - b.start })
	var b bytes.Buffer
	last := 0
	for _, e := range edits {
		b.Write(data[last:e.start])
		b.WriteString(e.text)
		last = e.end
	}
	b.Write(data[last:])
	return b.Bytes()
}
