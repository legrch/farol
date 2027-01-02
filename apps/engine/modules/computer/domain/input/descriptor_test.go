package input

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestDescriptor(t *testing.T) {
	item := Schema{
		Kind: Object,
		Fields: []Field{{
			Name: "n",
			Schema: Schema{
				Kind:  Count,
				Least: new(int64(0)),
				Most:  new(int64(9)),
			},
		}},
	}
	schema := Schema{
		Kind: Object,
		Fields: []Field{
			{
				Name: "a",
				Schema: Schema{
					Kind:    Text,
					Least:   new(int64(1)),
					Pattern: "^x$",
					Format:  "uuid",
				},
			},
			{
				Name:     "b",
				Optional: true,
				Schema: Schema{
					Kind:     Text,
					Nullable: true,
				},
			},
			{
				Name:     "c",
				Optional: true,
				Schema: Schema{
					Kind:  List,
					Items: &item,
					Most:  new(int64(2)),
				},
			},
			{Name: "d", Optional: true, Schema: Schema{Kind: Flag}},
		},
	}
	want := `{"type":"object","$schema":"https://json-schema.org/draft/2020-12/schema","properties":{` +
		`"a":{"type":"string","minLength":1,"format":"uuid","pattern":"^x$"},` +
		`"b":{"anyOf":[{"type":"string"},{"type":"null"}]},` +
		`"c":{"maxItems":2,"type":"array","items":{"type":"object","properties":{"n":{"type":"integer","minimum":0,"maximum":9}},"required":["n"],"additionalProperties":false}},` +
		`"d":{"type":"boolean"}},"required":["a"],"additionalProperties":false}`
	if got := string(document.Compact(schema.Descriptor())); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := string(document.Compact(Schema{Kind: Object}.Descriptor())); got != `{"type":"object","$schema":"https://json-schema.org/draft/2020-12/schema","properties":{},"additionalProperties":false}` {
		t.Error(got)
	}
}
