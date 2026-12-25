package connector

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// declaredRefusals reads the Refusal constants from the package source, so a
// new code cannot be added without a row that records TypeScript's side of it.
func declaredRefusals(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			value, ok := node.(*ast.ValueSpec)
			if !ok {
				return true
			}
			if kind, ok := value.Type.(*ast.Ident); !ok || kind.Name != "Refusal" {
				return true
			}
			for _, expression := range value.Values {
				literal, ok := expression.(*ast.BasicLit)
				if !ok {
					t.Fatalf("%s: a refusal is not a literal", name)
				}
				code, err := strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatal(err)
				}
				codes = append(codes, code)
			}
			return true
		})
	}
	slices.Sort(codes)
	return codes
}

func TestEveryRefusalHasARow(t *testing.T) {
	// Withheld access and the owner's Disconnect over a folder change are Go's
	// own: the desktop never decided over them.
	// The health check and the choice of a client moved here with their own tables.
	recorded := []string{string(RefusedWithheld), string(RefusedDisconnected),
		string(RefusedAppNotReady), string(RefusedExited), string(RefusedStop)}
	note := func(value any) {
		if object, ok := value.(map[string]any); ok {
			if code, ok := object["refusal"].(string); ok && !slices.Contains(recorded, code) {
				recorded = append(recorded, code)
			}
		}
	}
	for _, row := range recordRows(t) {
		var input any
		decodeExact(t, row.Input, &input)
		note(input)
		note(row.Answer)
	}
	for _, row := range verdictRows(t) {
		note(row.Answer)
	}
	slices.Sort(recorded)
	if declared := declaredRefusals(t); !slices.Equal(declared, recorded) {
		t.Fatalf("declared %v\nrecorded %v", declared, recorded)
	}
	if RefusedInput.Error() != "SETTINGS_INPUT_INVALID" {
		t.Fatal("a refusal reads as its code")
	}
}
