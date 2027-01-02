package catalogue

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/input"
)

// The rules that the published schemas only describe, at their edges.
func TestRules(t *testing.T) {
	long := strings.Repeat("a/", 2048)
	for name, test := range map[string]struct {
		schema input.Schema
		value  any
		want   bool
	}{
		"id":                       {id, "a.b_c:/-", true},
		"id of 128":                {id, strings.Repeat("a", 128), true},
		"id of 129":                {id, strings.Repeat("a", 129), false},
		"id with a newline":        {id, "a\n", false},
		"path":                     {file, "a/b.ts", true},
		"path of 4095":             {file, long[:4095], true},
		"path of 4097":             {file, long + "a", false},
		"path of 4096 units":       {file, strings.Repeat("😀", 2048), true},
		"path of 4098 units":       {file, strings.Repeat("😀", 2049), false},
		"path with a lone half":    {file, "a\xed\xa0\x80", true},
		"empty path":               {file, "", false},
		"rooted path":              {file, "/a", false},
		"path upwards":             {file, "a/../b", false},
		"path with DEL":            {file, "a\x7f", false},
		"the root as a file":       {file, ".", false},
		"the root as a scope":      {scope, ".", true},
		"content at the bound":     {content, strings.Repeat("é", window/2), true},
		"content past the bound":   {content, strings.Repeat("é", window/2) + "a", false},
		"content with NUL":         {content, "a\x00", false},
		"content with a lone half": {content, "\xed\xa0\x80", false},
		"message at the bound":     {message, strings.Repeat("m", 8<<10), true},
		"message past the bound":   {message, strings.Repeat("m", 8<<10+1), false},
		"empty message":            {message, "", false},
		"pattern with a newline":   {search(), "a\nb", false},
		"pattern past its bytes":   {search(), strings.Repeat("é", 2049), false},
		"nullable digest":          {nullable(digest), nil, true},
		"digest":                   {digest, nil, false},
		"edits at the total":       {edits(), []any{edit(strings.Repeat("a", window/2), strings.Repeat("b", window/2))}, true},
		"edits past the total":     {edits(), []any{edit(strings.Repeat("a", window/2), strings.Repeat("b", window/2)), edit("a", "b")}, false},
		"edit of nothing":          {edits(), []any{edit("", "b")}, false},
		"edit to the same":         {edits(), []any{edit("a", "a")}, false},
		"no edits":                 {edits(), []any{}, false},
	} {
		if got := test.schema.Check(test.value); (got == "") != test.want {
			t.Errorf("%s: %q", name, got)
		}
	}
	same := document.New(document.Pair{
		Key:   "operationId",
		Value: "a",
	}, document.Pair{
		Key:   "handle",
		Value: "h",
	}, document.Pair{
		Key:   "cancelOperationId",
		Value: "a",
	})
	if got := cancel().Check(same); got != cancelRule {
		t.Errorf("%q", got)
	}
}

func edit(from, to string) *document.Object {
	return document.New(document.Pair{
		Key:   "oldText",
		Value: from,
	}, document.Pair{
		Key:   "newText",
		Value: to,
	})
}

// No arguments make the check of any tool panic, and what passes it still does
// after it is cleaned.
func FuzzArguments(f *testing.F) {
	for row, seed := range []string{`{}`, `{"checkId":{"length":1e999}}`, `{"challenge":"\ud800"}`, `{"edits":[{"oldText":[],"__proto__":1}],"edits":null}`} {
		f.Add(row, []byte(seed))
	}
	f.Fuzz(func(t *testing.T, row int, raw []byte) {
		value, err := document.Decode(raw)
		if err != nil {
			return
		}
		schema := table[uint(row)%uint(len(table))].Input
		if schema.Check(value) == "" && schema.Check(schema.Clean(value)) != "" {
			t.Errorf("cleaning broke %s", raw)
		}
	})
}
