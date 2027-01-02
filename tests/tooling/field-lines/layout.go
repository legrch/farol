package main

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"strings"
	"unicode/utf8"
)

type source struct {
	rel  string
	file *ast.File
	data []byte
	set  *token.FileSet
}

// Expanding a nested literal can make its containing row exceed the table limit.
func (s source) layout(edits []edit) ([]byte, error) {
	for len(edits) > 0 {
		data, err := format.Source(apply(s.data, edits))
		if err != nil {
			return nil, err
		}
		s.data = data
		s.file, err = parser.ParseFile(s.set, s.rel, data, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		edits = s.changes(func(token.Pos, string) {})
	}
	return s.data, nil
}

// comments are those between two positions.
func (s source) comments(from, to token.Pos) []*ast.Comment {
	var found []*ast.Comment
	for _, group := range s.file.Comments {
		for _, c := range group.List {
			if c.Pos() >= from && c.End() <= to {
				found = append(found, c)
			}
		}
	}
	return found
}

func (s source) changes(report func(token.Pos, string)) []edit {
	file := s.set.File(s.file.Pos())
	var edits []edit
	newline := func(pos token.Pos) {
		at := file.Offset(pos)
		edits = append(edits, edit{at, at, "\n"})
	}
	// Copy the type and tag for each name. Visit the copies on the next pass
	// so that edits inside an anonymous type cannot overlap this replacement.
	split := func(f *ast.Field) {
		rest := string(s.data[file.Offset(f.Names[len(f.Names)-1].End()):file.Offset(f.End())])
		for i, name := range f.Names[:len(f.Names)-1] {
			from, to := file.Offset(name.End()), file.Offset(f.Names[i+1].Pos())
			text := rest
			for _, c := range s.comments(name.End(), f.Names[i+1].Pos()) {
				text += " " + c.Text
				if strings.HasPrefix(c.Text, "//") {
					text += "\n"
				}
			}
			edits = append(edits, edit{from, to, strings.TrimSuffix(text, "\n") + "\n"})
		}
	}
	fields := func(list *ast.FieldList, what string) {
		previous := list.Opening
		for _, f := range list.List {
			start := f.Pos()
			if f.Doc != nil {
				start = f.Doc.Pos()
			}
			if file.Line(previous) == file.Line(start) || len(f.Names) > 1 {
				report(f.Pos(), what)
				if file.Line(previous) == file.Line(start) {
					newline(start)
				}
			}
			previous = f.End()
		}
		if len(list.List) > 0 && file.Line(previous) == file.Line(list.Closing) {
			newline(list.Closing)
		}
	}
	shortRow := func(row *ast.CompositeLit) bool {
		if !strings.HasSuffix(s.rel, "_test.go") || file.Line(row.Pos()) != file.Line(row.End()) {
			return false
		}
		start := file.Offset(file.LineStart(file.Line(row.Pos())))
		line, _, _ := bytes.Cut(s.data[start:], []byte("\n"))
		return utf8.RuneCount(line) <= 120
	}
	rows := map[ast.Expr]bool{}
	copied := map[*ast.Field]bool{}
	ast.Inspect(s.file, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.StructType:
			fields(v.Fields, "put each struct field on its own line")
			for _, f := range v.Fields.List {
				if len(f.Names) > 1 {
					split(f)
					copied[f] = true
				}
			}
		case *ast.Field:
			if copied[v] {
				return false
			}
		case *ast.InterfaceType:
			fields(v.Methods, "put each interface method on its own line")
		case *ast.CompositeLit:
			switch v.Type.(type) {
			case *ast.ArrayType, *ast.MapType:
				for _, item := range v.Elts {
					if kv, ok := item.(*ast.KeyValueExpr); ok {
						item = kv.Value
					}
					rows[item] = true
				}
			}
			if len(v.Elts) < 2 || rows[v] && shortRow(v) {
				break
			}
			shared := false
			for i, item := range v.Elts {
				if _, ok := item.(*ast.KeyValueExpr); !ok {
					return true
				}
				if i > 0 && file.Line(v.Elts[i-1].End()) == file.Line(item.Pos()) {
					report(item.Pos(), "put each named field on its own line")
					shared = true
				}
			}
			if !shared {
				break
			}
			previous := v.Lbrace
			for _, item := range v.Elts {
				if file.Line(previous) == file.Line(item.Pos()) {
					newline(item.Pos())
				}
				previous = item.End()
			}
			if file.Line(previous) == file.Line(v.Rbrace) {
				// Ignore commas in comments when looking for a trailing comma.
				tail := s.data[file.Offset(previous):file.Offset(v.Rbrace)]
				for _, c := range s.comments(previous, v.Rbrace) {
					tail = bytes.Replace(tail, []byte(c.Text), nil, 1)
				}
				if !bytes.ContainsRune(tail, ',') {
					at := file.Offset(previous)
					edits = append(edits, edit{at, at, ","})
				}
				newline(v.Rbrace)
			}
		}
		return true
	})
	return edits
}
