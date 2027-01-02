// Package unused finds the production functions of a program that no production
// code calls, so that code which only tests reach does not stay.
package unused

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Function is a function or method that no production code uses.
type Function struct {
	Name    string // New, Service.Read or (*Service).Read
	Package string // the import path without the module prefix
	File    string // relative to the module, with slashes
}

// Find lists the unused functions of this module in the packages that the
// patterns reach, as they are built for goos without cgo.
func Find(dir, goos string, patterns ...string) ([]Function, error) {
	found, err := search(dir, goos, patterns, nil)
	return found.functions, err
}

type result struct {
	functions []Function
	beside    []Function      // those that the kept functions do not call either
	files     map[string]bool // every file of this module that was read
}

type listed struct {
	ImportPath string
	Dir        string
	GoFiles    []string
	Export     string
	Standard   bool
	ImportMap  map[string]string
	Module     *struct {
		Path      string
		Dir       string
		GoVersion string
		Main      bool
	}
}

func list(dir, goos string, patterns []string) ([]listed, error) {
	arguments := []string{"list", "-export", "-deps",
		"-json=ImportPath,Dir,GoFiles,Export,Standard,Module,ImportMap"}
	command := exec.Command("go", append(arguments, patterns...)...)
	command.Dir = dir
	command.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("go list for %s: %w: %s", goos, err, stderr.String())
	}
	var packages []listed
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var entry listed
		if err := decoder.Decode(&entry); errors.Is(err, io.EOF) {
			return packages, nil
		} else if err != nil {
			return nil, fmt.Errorf("go list for %s: %w", goos, err)
		}
		packages = append(packages, entry)
	}
}

// imports answers the imports of one own package: the own packages that were
// checked before it, so that one object is one pointer, and all others from
// their export files.
type imports struct {
	own      map[string]*types.Package
	exported types.Importer
	renamed  map[string]string
}

func (i imports) Import(path string) (*types.Package, error) {
	if actual, ok := i.renamed[path]; ok {
		path = actual
	}
	if own, ok := i.own[path]; ok {
		return own, nil
	}
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	return i.exported.Import(path)
}

type program struct {
	fset       *token.FileSet
	info       *types.Info
	own        []*types.Package
	imported   []*types.Package
	module     string
	root       string
	files      map[string]bool
	declared   []*ast.FuncDecl
	used       map[*types.Func]bool // called by no function: the walk starts here
	calls      map[*types.Func][]*types.Func
	anyNamed   map[string]bool // used whatever type declares it
	interfaces []*types.Interface
	generic    []*types.Interface
}

func load(dir, goos string, patterns []string) (*program, []*ast.File, error) {
	packages, err := list(dir, goos, patterns)
	if err != nil {
		return nil, nil, err
	}
	loaded := &program{
		fset: token.NewFileSet(),
		info: &types.Info{
			Types: map[ast.Expr]types.TypeAndValue{},
			Defs:  map[*ast.Ident]types.Object{},
			Uses:  map[*ast.Ident]types.Object{},
		},
		files: map[string]bool{},
		used:  map[*types.Func]bool{},
		calls: map[*types.Func][]*types.Func{},
		// Methods that the standard library asks for through an interface that no
		// export data shows: errors, flag, encoding/json and net/http.
		anyNamed: map[string]bool{
			"Is":               true,
			"As":               true,
			"Unwrap":           true,
			"IsBoolFlag":       true,
			"IsZero":           true,
			"SetReadDeadline":  true,
			"SetWriteDeadline": true,
			"EnableFullDuplex": true,
			"FlushError":       true,
		},
	}
	exports := map[string]string{}
	for _, entry := range packages {
		exports[entry.ImportPath] = entry.Export
	}
	exported := importer.ForCompiler(loaded.fset, "gc", func(path string) (io.ReadCloser, error) {
		if exports[path] == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(exports[path])
	})
	own := map[string]*types.Package{}
	var files []*ast.File
	for _, entry := range packages {
		if entry.Module == nil || !entry.Module.Main {
			if entry.Export == "" {
				continue
			}
			imported, err := exported.Import(entry.ImportPath)
			if err != nil {
				return nil, nil, fmt.Errorf("import %s: %w", entry.ImportPath, err)
			}
			loaded.imported = append(loaded.imported, imported)
			continue
		}
		// Go's test cache learns from this which folder a new file would change.
		if _, err := os.ReadDir(entry.Dir); err != nil {
			return nil, nil, err
		}
		loaded.module, loaded.root = entry.Module.Path, entry.Module.Dir
		var parsed []*ast.File
		for _, name := range entry.GoFiles {
			path := filepath.Join(entry.Dir, name)
			file, err := parser.ParseFile(loaded.fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return nil, nil, err
			}
			relative, err := loaded.relative(path)
			if err != nil {
				return nil, nil, err
			}
			loaded.files[relative] = true
			parsed = append(parsed, file)
		}
		config := types.Config{
			Importer: imports{
				own:      own,
				exported: exported,
				renamed:  entry.ImportMap,
			},
			Sizes:     types.SizesFor("gc", runtime.GOARCH),
			GoVersion: "go" + entry.Module.GoVersion,
		}
		checked, err := config.Check(entry.ImportPath, loaded.fset, parsed, loaded.info)
		if err != nil {
			return nil, nil, fmt.Errorf("type check %s for %s: %w", entry.ImportPath, goos, err)
		}
		own[entry.ImportPath] = checked
		loaded.own = append(loaded.own, checked)
		files = append(files, parsed...)
	}
	return loaded, files, nil
}

func (p *program) relative(path string) (string, error) {
	relative, err := filepath.Rel(p.root, path)
	return filepath.ToSlash(relative), err
}

// connect records which function names which. What is named outside a function
// is used as it is.
func (p *program) connect(files []*ast.File) {
	for _, file := range files {
		for _, declaration := range file.Decls {
			if function, ok := declaration.(*ast.FuncDecl); ok {
				p.declared = append(p.declared, function)
			}
		}
	}
	slices.SortFunc(p.declared, func(a, b *ast.FuncDecl) int { return int(a.Pos() - b.Pos()) })
	for name, object := range p.info.Uses {
		function, ok := object.(*types.Func)
		if !ok {
			continue
		}
		function = function.Origin()
		after, _ := slices.BinarySearchFunc(p.declared, name.Pos(), func(declaration *ast.FuncDecl, at token.Pos) int {
			if declaration.Pos() <= at {
				return -1
			}
			return 1
		})
		if after == 0 || name.Pos() >= p.declared[after-1].End() {
			p.used[function] = true
			continue
		}
		caller, ok := p.info.Defs[p.declared[after-1].Name].(*types.Func)
		if !ok || p.starts(caller) {
			p.used[function] = true
			continue
		}
		p.calls[caller] = append(p.calls[caller], function)
	}
}

// starts tells whether Go itself, or a method name that the standard library
// asks for, calls the function.
func (p *program) starts(function *types.Func) bool {
	name := function.Name()
	if function.Signature().Recv() != nil {
		return p.anyNamed[name]
	}
	return name == "_" || name == "init" || name == "main" || p.generated(function)
}

func (p *program) within(function *types.Func) string {
	return strings.TrimPrefix(strings.TrimPrefix(function.Pkg().Path(), p.module), "/")
}

func (p *program) generated(function *types.Func) bool {
	within := p.within(function)
	return within == "gen" || strings.HasPrefix(within, "gen/")
}

// reached are the functions that the program comes to, from what is used as it
// is and from the ones given.
func (p *program) reached(from []*types.Func) map[*types.Func]bool {
	found := map[*types.Func]bool{}
	next := slices.AppendSeq(slices.Clone(from), maps.Keys(p.used))
	for len(next) > 0 {
		function := next[len(next)-1]
		next = next[:len(next)-1]
		if !found[function] {
			found[function] = true
			next = append(next, p.calls[function]...)
		}
	}
	return found
}

// collect keeps an interface with methods. A generic one cannot be asked whether
// a type implements it, so it is kept apart and compared by names.
func (p *program) collect(candidate types.Type, seen map[types.Type]bool) {
	if candidate == nil || seen[candidate] {
		return
	}
	seen[candidate] = true
	found, ok := candidate.Underlying().(*types.Interface)
	if !ok || found.NumMethods() == 0 {
		return
	}
	named, _ := types.Unalias(candidate).(*types.Named)
	generic := named != nil && named.TypeParams().Len() > 0 && named.TypeArgs().Len() == 0
	if generic || parametric(found) {
		p.generic = append(p.generic, found)
		return
	}
	p.interfaces = append(p.interfaces, found)
}

// parametric tells whether a method of the interface mentions a type parameter.
func parametric(found *types.Interface) bool {
	seen := map[types.Type]bool{}
	var mentions func(types.Type) bool
	mentions = func(candidate types.Type) bool {
		if seen[candidate] {
			return false
		}
		seen[candidate] = true
		switch value := candidate.(type) {
		case *types.TypeParam:
			return true
		case *types.Alias:
			return mentions(types.Unalias(value))
		case *types.Named:
			for argument := range value.TypeArgs().Types() {
				if mentions(argument) {
					return true
				}
			}
		case *types.Pointer:
			return mentions(value.Elem())
		case *types.Slice:
			return mentions(value.Elem())
		case *types.Array:
			return mentions(value.Elem())
		case *types.Chan:
			return mentions(value.Elem())
		case *types.Map:
			return mentions(value.Key()) || mentions(value.Elem())
		case *types.Signature:
			return mentions(value.Params()) || mentions(value.Results())
		case *types.Tuple:
			for variable := range value.Variables() {
				if mentions(variable.Type()) {
					return true
				}
			}
		case *types.Struct:
			for field := range value.Fields() {
				if mentions(field.Type()) {
					return true
				}
			}
		case *types.Interface:
			for method := range value.Methods() {
				if mentions(method.Type()) {
					return true
				}
			}
		}
		return false
	}
	return mentions(found)
}

// satisfied marks the methods that a type of this module gives to an interface.
func (p *program) satisfied() {
	seen := map[types.Type]bool{}
	p.collect(types.Universe.Lookup("error").Type(), seen)
	for _, value := range p.info.Types {
		p.collect(value.Type, seen)
	}
	for _, scoped := range slices.Concat(p.own, p.imported) {
		for _, name := range scoped.Scope().Names() {
			if object, ok := scoped.Scope().Lookup(name).(*types.TypeName); ok {
				p.collect(object.Type(), seen)
			}
		}
	}
	// Defs, not the scopes: a type may be declared inside a function.
	for _, object := range p.info.Defs {
		declared, ok := object.(*types.TypeName)
		if !ok || declared.IsAlias() {
			continue
		}
		named, ok := declared.Type().(*types.Named)
		if !ok || types.IsInterface(named) {
			continue
		}
		if named.TypeParams().Len() > 0 {
			p.byName(named)
			continue
		}
		// A pointer has every method of its type, so one without any, or without
		// one of the names, is not asked. It also keeps the search short.
		names := map[string]bool{}
		for method := range types.NewMethodSet(types.NewPointer(named)).Methods() {
			names[method.Obj().Name()] = true
		}
		if len(names) == 0 {
			continue
		}
		for _, wanted := range p.generic {
			p.namesakes(named, wanted)
		}
		for _, implementer := range []types.Type{named, types.NewPointer(named)} {
			for _, wanted := range p.interfaces {
				if !has(names, wanted) || !types.Implements(implementer, wanted) {
					continue
				}
				for method := range wanted.Methods() {
					given, _, _ := types.LookupFieldOrMethod(implementer, false, method.Pkg(), method.Name())
					if function, ok := given.(*types.Func); ok {
						p.used[function.Origin()] = true
					}
				}
			}
		}
	}
}

// has tells whether every method of the interface has its name among these.
func has(names map[string]bool, wanted *types.Interface) bool {
	for method := range wanted.Methods() {
		if !names[method.Name()] {
			return false
		}
	}
	return true
}

// namesakes marks the methods that share their names with those of a generic
// interface, when the type has all of them.
func (p *program) namesakes(named *types.Named, wanted *types.Interface) {
	var given []*types.Func
	for method := range wanted.Methods() {
		found, _, _ := types.LookupFieldOrMethod(types.NewPointer(named), false, method.Pkg(), method.Name())
		function, ok := found.(*types.Func)
		if !ok {
			return
		}
		given = append(given, function.Origin())
	}
	for _, function := range given {
		p.used[function] = true
	}
}

// byName marks the methods of a generic type that share a name with a method of
// an interface.
func (p *program) byName(named *types.Named) {
	wanted := map[string]bool{}
	for _, found := range slices.Concat(p.interfaces, p.generic) {
		for method := range found.Methods() {
			wanted[method.Name()] = true
		}
	}
	for method := range named.Methods() {
		if wanted[method.Name()] {
			p.used[method.Origin()] = true
		}
	}
}

// describe names a declared function as a report shows it.
func (p *program) describe(declaration *ast.FuncDecl, function *types.Func) (Function, error) {
	name := function.Name()
	if receiver := function.Signature().Recv(); receiver != nil {
		holder, pointer := types.Unalias(receiver.Type()), false
		if to, ok := holder.(*types.Pointer); ok {
			holder, pointer = types.Unalias(to.Elem()), true
		}
		named, ok := holder.(*types.Named)
		if !ok {
			return Function{}, fmt.Errorf("method %s has no named receiver", function.FullName())
		}
		if pointer {
			name = "(*" + named.Obj().Name() + ")." + name
		} else {
			name = named.Obj().Name() + "." + name
		}
	}
	file, err := p.relative(p.fset.Position(declaration.Pos()).Filename)
	return Function{
		Name:    name,
		Package: p.within(function),
		File:    file,
	}, err
}

// unused answers what the program does not reach, and what is left of it when
// the functions that keep names count as reached.
func (p *program) unused(keep func(Function) bool) (all, beside []Function, err error) {
	described := map[*types.Func]Function{}
	var kept []*types.Func
	for _, declaration := range p.declared {
		// The checker records no object for init.
		function, ok := p.info.Defs[declaration.Name].(*types.Func)
		if !ok || p.starts(function) || p.generated(function) {
			continue
		}
		shown, err := p.describe(declaration, function)
		if err != nil {
			return nil, nil, err
		}
		described[function] = shown
		if keep != nil && keep(shown) {
			kept = append(kept, function)
		}
	}
	left := func(from []*types.Func) []Function {
		var found []Function
		reached := p.reached(from)
		for function, shown := range described {
			if !reached[function] {
				found = append(found, shown)
			}
		}
		slices.SortFunc(found, func(a, b Function) int {
			return strings.Compare(a.Package+" "+a.Name+" "+a.File, b.Package+" "+b.Name+" "+b.File)
		})
		return found
	}
	return left(nil), left(kept), nil
}

func search(dir, goos string, patterns []string, keep func(Function) bool) (result, error) {
	loaded, files, err := load(dir, goos, patterns)
	if err != nil {
		return result{}, err
	}
	loaded.connect(files)
	loaded.satisfied()
	all, beside, err := loaded.unused(keep)
	return result{
		functions: all,
		beside:    beside,
		files:     loaded.files,
	}, err
}
