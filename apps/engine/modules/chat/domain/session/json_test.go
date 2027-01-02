package session

import (
	"crypto/sha256"
	"encoding/hex"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
)

// The rows were recorded from the TypeScript this package replaced.
// They hold lone surrogates, so this package's own Parse reads them.
func rows(t *testing.T, name string) map[string]any {
	t.Helper()
	data, err := os.ReadFile("../../../../../../tests/fixtures/context-" + name + "-rows.json")
	if err != nil {
		t.Fatal(err)
	}
	value, ok := codec.Parse(data)
	if !ok {
		t.Fatalf("%s rows do not parse", name)
	}
	return members(value)
}

func members(value any) map[string]any {
	out := map[string]any{}
	object, _ := value.(codec.Object)
	for _, member := range object {
		out[member.Name] = member.Value
	}
	return out
}

func elements(t *testing.T, value any) []any {
	t.Helper()
	out, ok := value.([]any)
	if !ok || len(out) == 0 {
		t.Fatalf("no rows: %v", value)
	}
	return out
}

func str(value any) string {
	s, _ := value.(string)
	return s
}

func optional(value any) *string {
	if s, ok := value.(string); ok {
		return &s
	}
	return nil
}

// declared returns the values of every constant of a type in this package, so
// that a new code or phase cannot go without a row.
func declared(t *testing.T, kind string, files ...string) []string {
	t.Helper()
	var out []string
	for _, name := range files {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			group, ok := decl.(*ast.GenDecl)
			if !ok || group.Tok != token.CONST {
				continue
			}
			for _, spec := range group.Specs {
				value := spec.(*ast.ValueSpec)
				if ident, ok := value.Type.(*ast.Ident); !ok || ident.Name != kind {
					continue
				}
				text, err := strconv.Unquote(value.Values[0].(*ast.BasicLit).Value)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, text)
			}
		}
	}
	slices.Sort(out)
	return out
}

// declaredCodes returns the codes that one block of the errors of the domain
// declares: that of the session, or that of the checkpoint.
func declaredCodes(t *testing.T, block string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "../errors.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.CONST || group.Doc == nil || strings.TrimSpace(group.Doc.Text()) != block {
			continue
		}
		for _, spec := range group.Specs {
			text, err := strconv.Unquote(spec.(*ast.ValueSpec).Values[0].(*ast.BasicLit).Value)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, text)
		}
	}
	if len(out) == 0 {
		t.Fatal("no code is declared under:", block)
	}
	slices.Sort(out)
	return out
}

var macro = regexp.MustCompile(`~([RL])«([^«»]*)»(\d+)~`)

func expand(text string) string {
	for {
		found := macro.FindStringSubmatchIndex(text)
		if found == nil {
			return text
		}
		count, _ := strconv.Atoi(text[found[6]:found[7]])
		unit := text[found[4]:found[5]]
		separator := ""
		if text[found[2]:found[3]] == "L" {
			separator = ","
		}
		value := strings.TrimSuffix(strings.Repeat(unit+separator, count), separator)
		text = text[:found[0]] + value + text[found[1]:]
	}
}

func parsed(t *testing.T, text any) any {
	t.Helper()
	value, ok := codec.Parse([]byte(expand(str(text))))
	if !ok {
		t.Fatalf("row input does not parse: %v", text)
	}
	return value
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestParseAndEncodeAsJavaScriptDoes(t *testing.T) {
	document := rows(t, "value")
	inputs := map[string][]map[string]any{}
	for _, raw := range elements(t, document["texts"]) {
		inputs["texts"] = append(inputs["texts"], members(raw))
	}
	for _, raw := range elements(t, document["bytes"]) {
		inputs["bytes"] = append(inputs["bytes"], members(raw))
	}
	for section, list := range inputs {
		for i, row := range list {
			var data []byte
			if section == "texts" {
				data = []byte(str(row["input"]))
			} else {
				for _, b := range row["input"].([]any) {
					data = append(data, byte(b.(float64)))
				}
			}
			value, ok := codec.Parse(data)
			if ok == (row["refused"] == true) {
				t.Errorf("%s %d %q: parsed=%v", section, i, data, ok)
				continue
			}
			if !ok {
				continue
			}
			got := Encode(value)
			if string(got) != str(row["json"]) || digestOf(got) != str(row["digest"]) {
				t.Errorf("%s %d %q: %q want %q", section, i, data, got, row["json"])
			}
		}
	}
}

func TestMeasuresTextAsJavaScriptDoes(t *testing.T) {
	lone := string(codec.AppendSurrogate(nil, 0xD800))
	for text, want := range map[string][2]int{
		"":         {0, 0},
		"a":        {1, 1},
		"é":        {1, 1},
		"漢":        {1, 1},
		"😀":        {1, 2},
		"a😀b":      {3, 4},
		lone:       {1, 1},
		lone + "a": {2, 2},
	} {
		if points(text) != want[0] || units(text) != want[1] {
			t.Errorf("%q: points %d units %d", text, points(text), units(text))
		}
	}
	if got := trim("\ufeff" + lone + " \u0085 "); got != lone+" \u0085" {
		t.Errorf("trim: %q", got)
	}
}

func TestReadsStrictSchemaFields(t *testing.T) {
	object := codec.Object{{
		Name:  "a",
		Value: 1.0,
	}, {
		Name:  "b",
		Value: nil,
	}}
	for _, c := range []struct {
		names []string
		ok    bool
	}{
		{[]string{"a", "b"}, true}, {[]string{"a", "b", "c?"}, true}, {[]string{"a?", "b?"}, true},
		{[]string{"a"}, false}, {[]string{"a", "b", "c"}, false}, {[]string{"a", "c?"}, false},
	} {
		if _, ok := Fields(object, c.names...); ok != c.ok {
			t.Errorf("%v: %v", c.names, ok)
		}
	}
	if _, ok := Fields([]any{}); ok {
		t.Error("a list is not an object")
	}
	for value, ok := range map[any]bool{
		1.0:                true,
		9007199254740991.0: true,
		0.0:                false,
		-1.0:               false,
		1.5:                false,
		9007199254740992.0: false,
		"1":                false,
		nil:                false,
	} {
		if _, got := Positive(value); got != ok {
			t.Errorf("Positive(%v) = %v", value, got)
		}
	}
	for _, c := range []struct {
		value any
		ok    bool
	}{{"ab", true}, {"😀😀", true}, {"abc", false}, {"", false}, {nil, false}, {1.0, false}} {
		if _, ok := Text(c.value, 2); ok != c.ok {
			t.Errorf("Text(%v) = %v", c.value, ok)
		}
		if got, ok := Nullable(c.value, 2); ok != (c.ok || c.value == nil) || (c.value == nil && got != nil) {
			t.Errorf("Nullable(%v) = %v %v", c.value, got, ok)
		}
	}
}

func TestRepresentable(t *testing.T) {
	nested := func(depth int) any {
		var value any = 1.0
		for range depth {
			value = []any{value}
		}
		return value
	}
	object := codec.Object{}
	object = append(object, codec.Member{
		Name:  "self",
		Value: nil,
	})
	object[0].Value = object
	for name, value := range map[string]any{
		"null":             nil,
		"false":            false,
		"zero":             0.0,
		"text":             "a\u2028\U0001F600",
		"a lone high half": "\xed\xa0\x80",
		"a lone low half":  "\xed\xb0\x80",
		"low before high":  "\xed\xb0\x80\xed\xa0\x80",
		"halves apart":     "\xed\xa0\x80a\xed\xb0\x80",
		"a replacement":    "\ufffd",
		"empty":            codec.Object{},
		"nil list":         []any(nil),
		"indexes first": codec.Object{{
			Name:  "0",
			Value: 1.0,
		}, {
			Name:  "2",
			Value: nil,
		}, {
			Name:  "b",
			Value: nil,
		}, {
			Name:  "a",
			Value: nil,
		}},
		"at the bound": nested(10000),
	} {
		if !Representable(value) {
			t.Errorf("%s refused", name)
		}
		read, ok := codec.Parse(Encode(value))
		if !ok || string(Encode(read)) != string(Encode(value)) {
			t.Errorf("%s does not read back", name)
		}
	}
	for name, value := range map[string]any{
		"int":              1,
		"float32":          float32(1),
		"map":              map[string]any{},
		"nil pointer":      (*string)(nil),
		"strings":          []string{},
		"not a number":     math.NaN(),
		"infinity":         math.Inf(-1),
		"a byte":           "\xff",
		"a cut character":  "\xed\xa0",
		"an overlong form": "\xc0\x80",
		"a pair apart":     "\xed\xa0\x80\xed\xb0\x80",
		"inside a list":    []any{[]any{1}},
		"inside an object": codec.Object{{
			Name: "a",
			Value: codec.Object{{
				Name:  "b",
				Value: 1,
			}},
		}},
		"a repeated name": codec.Object{{
			Name:  "a",
			Value: nil,
		}, {
			Name:  "a",
			Value: nil,
		}},
		"an index after a name": codec.Object{{
			Name:  "a",
			Value: nil,
		}, {
			Name:  "0",
			Value: nil,
		}},
		"indexes reversed": codec.Object{{
			Name:  "2",
			Value: nil,
		}, {
			Name:  "0",
			Value: nil,
		}},
		"a name that is a byte": codec.Object{{
			Name:  "\xff",
			Value: nil,
		}},
		"past the bound": nested(10001),
		"an object past the bound": codec.Object{{
			Name:  "a",
			Value: nested(10000),
		}},
		"a cycle": object,
	} {
		if Representable(value) {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestCopySharesNothing(t *testing.T) {
	value := []any{codec.Object{{
		Name:  "a",
		Value: []any{1.0},
	}}, "s", nil, []any(nil)}
	before := string(Encode(value))
	copied := Copy(value).([]any)
	if string(Encode(copied)) != before {
		t.Fatalf("copy %s", Encode(copied))
	}
	copied[0].(codec.Object)[0].Value.([]any)[0] = 2.0
	copied[1] = "t"
	if string(Encode(value)) != before {
		t.Errorf("the copy reaches the value: %s", Encode(value))
	}
}
