// Command rename-imports names the imports of a file as GO_IMPORT_NAME of the
// Go architecture check asks, and every use of those packages in the file:
//
//	node tooling/check-go-architecture.mjs --rule GO_IMPORT_NAME >list
//	go run ./tests/tooling/rename-imports . list
//
// It changes nothing else. A file in which a new name is taken is left as it is
// and named with the reason, for a person to free the name. It lies under tests,
// because the architecture admits no program under tooling.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var finding = regexp.MustCompile(`GO_IMPORT_NAME (\S+): imports (\S+) (?:as|with the alias) \S+; its name is (\S+)(?: without an alias)?$`)

var majorVersion = regexp.MustCompile(`^v\d+$`)

const (
	needless = "alias not needed"
	wrong    = "suffix wrong"
	missing  = "missing suffix"
)

type edit struct {
	from int
	to   int
	text string
}

type tree struct {
	root   string
	module string
}

// result is what became of one file: the findings by kind when it was renamed,
// or the reason it was not.
type result struct {
	kinds map[string]int
	skip  string
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: rename-imports <repository> <list of GO_IMPORT_NAME>")
		os.Exit(2)
	}
	list, err := os.ReadFile(os.Args[2])
	if err == nil {
		err = run(os.Args[1], string(list), os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(root, list string, out io.Writer) error {
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return err
	}
	_, module, _ := strings.Cut(string(mod), "module ")
	module, _, _ = strings.Cut(module, "\n")
	t := tree{root, strings.TrimSpace(module)}
	wanted := map[string]map[string]string{}
	for line := range strings.Lines(list) {
		if m := finding.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			if wanted[m[1]] == nil {
				wanted[m[1]] = map[string]string{}
			}
			wanted[m[1]][m[2]] = m[3]
		}
	}
	if len(wanted) == 0 {
		return errors.New("the list holds no GO_IMPORT_NAME finding")
	}
	// Every file is judged against the tree as it was, then all are written.
	written := map[string][]byte{}
	kinds, renamed, skipped := map[string]int{}, 0, 0
	for _, file := range slices.Sorted(maps.Keys(wanted)) {
		source, done, err := t.rename(file, wanted[file])
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		if done.skip != "" {
			skipped++
			fmt.Fprintf(out, "SKIP %s: %s\n", file, done.skip)
			continue
		}
		renamed++
		for kind, count := range done.kinds {
			kinds[kind] += count
		}
		written[file] = source
	}
	for file, source := range written {
		if err := os.WriteFile(filepath.Join(root, file), source, 0o644); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "%d files renamed, %d skipped; %s %d, %s %d, %s %d\n",
		renamed, skipped, needless, kinds[needless], wrong, kinds[wrong], missing, kinds[missing])
	return nil
}

func (t tree) rename(rel string, wanted map[string]string) ([]byte, result, error) {
	full := filepath.Join(t.root, rel)
	source, err := os.ReadFile(full)
	if err != nil {
		return nil, result{}, err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, full, source, parser.ParseComments)
	if err != nil {
		return nil, result{}, err
	}
	offset := func(p token.Pos) int { return fset.Position(p).Offset }
	// renames maps the name a use has now to the name it gets.
	renames, holders, kinds := map[string]string{}, map[string]string{}, map[string]int{}
	seen := map[string]bool{}
	var edits []edit
	for _, spec := range file.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, result{}, err
		}
		if spec.Name != nil && spec.Name.Name == "_" {
			continue
		}
		clause, err := t.clause(imported)
		if err != nil {
			return nil, result{}, err
		}
		name := clause
		if spec.Name != nil {
			name = spec.Name.Name
		}
		want, renamed := wanted[imported]
		if renamed && name == "." {
			return nil, result{skip: fmt.Sprintf("%s is imported with a dot, and its uses carry no name", imported)}, nil
		}
		final := name
		if renamed {
			final = want
			if name != want {
				renames[name] = want
			}
		}
		if holder, taken := holders[final]; taken && holder != imported {
			return nil, result{skip: fmt.Sprintf("the name %s is held by the import of %s", final, holder)}, nil
		}
		holders[final] = imported
		if !renamed {
			continue
		}
		if seen[imported] {
			// The package is imported twice, and both would have one name.
			from := bytes.LastIndexByte(source[:offset(spec.Pos())], '\n') + 1
			to := offset(spec.End()) + bytes.IndexByte(source[offset(spec.End()):], '\n') + 1
			edits = append(edits, edit{from, to, ""})
			continue
		}
		seen[imported] = true
		switch {
		case want == clause:
			kinds[needless]++
			if spec.Name != nil {
				edits = append(edits, edit{offset(spec.Name.Pos()), offset(spec.Path.Pos()), ""})
			}
		case spec.Name != nil:
			kinds[wrong]++
			edits = append(edits, edit{offset(spec.Name.Pos()), offset(spec.Name.End()), want})
		default:
			kinds[missing]++
			edits = append(edits, edit{offset(spec.Path.Pos()), offset(spec.Path.Pos()), want + " "})
		}
	}
	if len(renames) > 0 {
		taken, err := t.declared(rel, file, fset)
		if err != nil {
			return nil, result{}, err
		}
		for _, name := range slices.Sorted(maps.Values(renames)) {
			if where, ok := taken[name]; ok {
				return nil, result{skip: fmt.Sprintf("%s is declared at %s", name, where)}, nil
			}
			if token.IsKeyword(name) || types.Universe.Lookup(name) != nil {
				return nil, result{skip: name + " is a word of the language"}, nil
			}
		}
	}
	// The resolver takes an earlier field or method of a type for the package
	// that a later one names; those hide nothing.
	members := map[any]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		var list *ast.FieldList
		switch n := n.(type) {
		case *ast.StructType:
			list = n.Fields
		case *ast.InterfaceType:
			list = n.Methods
		}
		if list != nil {
			for _, field := range list.List {
				members[field] = true
			}
		}
		return true
	})
	ast.Inspect(file, func(n ast.Node) bool {
		selector, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		x, ok := selector.X.(*ast.Ident)
		if ok && (x.Obj == nil || members[x.Obj.Decl]) {
			if want, ok := renames[x.Name]; ok {
				edits = append(edits, edit{offset(x.Pos()), offset(x.End()), want})
			}
		}
		return true
	})
	slices.SortFunc(edits, func(a, b edit) int { return b.from - a.from })
	out := slices.Clone(source)
	for _, e := range edits {
		out = slices.Concat(out[:e.from], []byte(e.text), out[e.to:])
	}
	// A longer name moves the columns of a formatted file.
	if before, err := format.Source(source); err == nil && bytes.Equal(before, source) {
		if out, err = format.Source(out); err != nil {
			return nil, result{}, err
		}
	}
	return out, result{kinds: kinds}, nil
}

// declared is every name the file declares, and every package name that a file
// of its package does, with the place.
func (t tree) declared(rel string, file *ast.File, fset *token.FileSet) (map[string]string, error) {
	names := map[string]string{}
	add := func(set *token.FileSet, ids ...ast.Expr) {
		for _, expr := range ids {
			if id, ok := expr.(*ast.Ident); ok {
				position := set.Position(id.Pos())
				names[id.Name] = fmt.Sprintf("%s:%d", filepath.Base(position.Filename), position.Line)
			}
		}
	}
	idents := func(set *token.FileSet, ids []*ast.Ident) {
		for _, id := range ids {
			add(set, id)
		}
	}
	fields := func(lists ...*ast.FieldList) {
		for _, list := range lists {
			if list != nil {
				for _, field := range list.List {
					idents(fset, field.Names)
				}
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			fields(n.Recv, n.Type.TypeParams)
			if n.Body != nil {
				fields(n.Type.Params, n.Type.Results)
			}
		case *ast.FuncLit:
			fields(n.Type.Params, n.Type.Results)
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				add(fset, n.Lhs...)
			}
		case *ast.RangeStmt:
			if n.Tok == token.DEFINE {
				add(fset, n.Key, n.Value)
			}
		case *ast.ValueSpec:
			idents(fset, n.Names)
		case *ast.TypeSpec:
			add(fset, n.Name)
			fields(n.TypeParams)
		}
		return true
	})
	siblings, err := filepath.Glob(filepath.Join(t.root, path.Dir(rel), "*.go"))
	if err != nil {
		return nil, err
	}
	for _, sibling := range siblings {
		set := token.NewFileSet()
		other, err := parser.ParseFile(set, sibling, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		if other.Name.Name != file.Name.Name {
			continue
		}
		for _, declaration := range other.Decls {
			switch d := declaration.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					add(set, d.Name)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.ValueSpec:
						idents(set, s.Names)
					case *ast.TypeSpec:
						add(set, s.Name)
					}
				}
			}
		}
	}
	return names, nil
}

// clause is the name a package goes by without an alias.
func (t tree) clause(imported string) (string, error) {
	base := path.Base(imported)
	dir, local := strings.CutPrefix(imported, t.module+"/")
	if !local {
		if majorVersion.MatchString(base) {
			return path.Base(path.Dir(imported)), nil
		}
		return base, nil
	}
	files, err := filepath.Glob(filepath.Join(t.root, dir, "*.go"))
	if err != nil {
		return "", err
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.PackageClauseOnly)
		if err != nil {
			return "", err
		}
		return parsed.Name.Name, nil
	}
	return base, nil
}
