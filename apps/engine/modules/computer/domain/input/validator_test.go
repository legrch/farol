package input

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// sample has one field of every kind that the tools use.
func sample() Schema {
	pair := Schema{
		Kind:   Object,
		Words:  "pair",
		Rule:   func(value any) bool { return value.(*document.Object).Text("x") != "" },
		Fields: []Field{{Name: "x", Schema: Schema{Kind: Text}}},
	}
	return Schema{
		Kind: Object,
		Fields: []Field{
			{
				Name: "text",
				Schema: Schema{
					Kind:  Text,
					Least: new(int64(1)),
					Most:  new(int64(3)),
				},
			},
			{
				Name:     "count",
				Optional: true,
				Schema: Schema{
					Kind:  Count,
					Least: new(int64(4)),
					Most:  new(int64(9)),
				},
			},
			{
				Name:     "wide",
				Optional: true,
				Schema: Schema{
					Kind:  Count,
					Least: new(int64(0)),
					Most:  new(int64(safe)),
				},
			},
			{Name: "flag", Optional: true, Schema: Schema{Kind: Flag}},
			{
				Name:     "id",
				Optional: true,
				Schema: Schema{
					Kind:    Text,
					Format:  "uuid",
					Pattern: UUID,
				},
			},
			{
				Name:     "hash",
				Optional: true,
				Schema: Schema{
					Kind:     Text,
					Pattern:  "^[a-f]{2}$",
					Nullable: true,
				},
			},
			{
				Name:     "list",
				Optional: true,
				Schema: Schema{
					Kind:  List,
					Items: &pair,
					Least: new(int64(1)),
					Most:  new(int64(2)),
				},
			},
		},
	}
}

// The words are the ones the JavaScript validator gave for a schema of this
// form; the registry's corpus holds them for the real tools.
func TestCheck(t *testing.T) {
	const text = `"text":"a"`
	for arguments, want := range map[string]string{
		`{` + text + `}`:                         "",
		`{}`:                                     "text: Invalid input: expected string, received undefined",
		`{"text":null}`:                          "text: Invalid input: expected string, received null",
		`{"text":""}`:                            "text: Too small: expected string to have >=1 characters",
		`{"text":"😀😀😀"}`:                         "",
		`{"text":"😀😀😀😀"}`:                        "text: Too big: expected string to have <=3 characters",
		`{"text":"\ud800\ud800\ud800"}`:          "",
		`{"text":[]}`:                            "text: Invalid input: expected string, received array, text: Too small: expected array to have >=1 items",
		`{"text":{"length":"0x9"}}`:              "text: Invalid input: expected string, received object, text: Too big: expected unknown to be <=3",
		`{"text":{"length":{}}}`:                 "text: Invalid input: expected string, received object, text: Too small: expected unknown to be >=1, text: Too big: expected unknown to be <=3",
		`{"text":1e400}`:                         "text: Invalid input: expected string, received Infinity",
		`{"text":"","text":"a"}`:                 "",
		`{` + text + `,"count":4}`:               "",
		`{` + text + `,"count":null}`:            "count: Invalid input: expected number, received null",
		`{` + text + `,"count":4.5}`:             "count: Invalid input: expected int, received number",
		`{` + text + `,"count":3}`:               "count: Too small: expected number to be >=4",
		`{` + text + `,"count":-1e400}`:          "count: Invalid input: expected number, received -Infinity",
		`{` + text + `,"wide":-0}`:               "",
		`{` + text + `,"wide":9007199254740991}`: "",
		`{` + text + `,"wide":9007199254740993}`: "wide: Too big: expected int to be <=9007199254740991, wide: Too big: expected number to be <=9007199254740991",
		`{` + text + `,"wide":-1e20}`:            "wide: Too small: expected int to be >=-9007199254740991, wide: Too small: expected number to be >=0",
		`{` + text + `,"flag":"true"}`:           "flag: Invalid input: expected boolean, received string",
		`{` + text + `,"id":"x"}`:                "id: Invalid UUID",
		`{` + text + `,"hash":null}`:             "",
		`{` + text + `,"hash":"zz"}`:             "hash: Invalid string: must match pattern /^[a-f]{2}$/u",
		`{` + text + `,"list":[{"x":"1"}]}`:      "",
		`{` + text + `,"list":[{"x":""},2]}`:     "list.0: pair, list.1: Invalid input: expected object, received number",
		`{` + text + `,"list":[{"x":"","y":1}]}`: "list.0: Unrecognized key: \"y\", list.0: pair",
		`{` + text + `,"list":[]}`:               "list: Too small: expected array to have >=1 items",
		`{` + text + `,"b":1,"7":1,"a\"":1}`:     `Unrecognized keys: "7", "b", "a""`,
		`{` + text + `,"é":null}`:                `Unrecognized key: "é"`,
	} {
		value, err := document.Decode([]byte(arguments))
		if err != nil {
			t.Fatal(arguments, err)
		}
		if got := sample().Check(value); got != want {
			t.Errorf("%s\ngot  %s\nwant %s", arguments, got, want)
		}
	}
	if got := (Schema{Kind: Object}).Check([]any{}); got != "Invalid input: expected object, received array" {
		t.Error(got)
	}
}

func TestClean(t *testing.T) {
	value, _ := document.Decode([]byte(`{"list":[{"x":"1"}],"hash":null,"text":"a"}`))
	if got := string(document.Compact(sample().Clean(value))); got != `{"text":"a","hash":null,"list":[{"x":"1"}]}` {
		t.Error(got)
	}
}

func TestLengths(t *testing.T) {
	for text, want := range map[string][2]int{
		"":              {0, 0},
		"aé€":           {3, 3},
		"😀":             {1, 2},
		"\xed\xa0\x80a": {2, 2},
	} {
		if Characters(text) != want[0] || Units(text) != want[1] {
			t.Errorf("%q: %d, %d", text, Characters(text), Units(text))
		}
	}
}

func FuzzCheck(f *testing.F) {
	for _, seed := range []string{`{}`, `null`, `{"text":{"length":[[1]]},"wide":1e999,"list":[{},[],null]}`, `{"text":"\ud800","__proto__":1,"id":""}`, `[1,"\udfff"]`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		value, err := document.Decode(raw)
		if err != nil {
			return
		}
		schema := sample()
		found := schema.Check(value)
		if found != schema.Check(value) {
			t.Error("two answers for", string(raw))
		}
		// What conforms still does once it is cleaned.
		if found == "" && schema.Check(schema.Clean(value)) != "" {
			t.Error("cleaning broke", string(raw))
		}
	})
}
