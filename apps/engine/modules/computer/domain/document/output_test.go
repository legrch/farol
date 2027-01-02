package document

import "testing"

func TestDecodeThenCompactSpellsAsJSONStringifyDoes(t *testing.T) {
	for _, row := range []struct {
		read    string
		written string
	}{
		{`[1.0,1e0,-0,1E400,100e-2]`, `[1,1,0,null,1]`},
		{`[1e21,1e20,1e-7,0.000001,-1.5e-7]`, `[1e+21,100000000000000000000,1e-7,0.000001,-1.5e-7]`},
		{`{"b":1,"10":2,"2":3,"a":4,"b":5,"01":6}`, `{"2":3,"10":2,"b":5,"a":4,"01":6}`},
		{`"\ud800 \udc00x \ud83d\ude00 \/ \u0041"`, `"\ud800 \udc00x ` + "\U0001F600" + ` / A"`},
		{"\"\\u001f\\b\\t\\n\\f\\r \\u2028<>&\"", "\"\\u001f\\b\\t\\n\\f\\r \u2028<>&\""},
		{` { "__proto__" : { } , "x" : [ true , false , null ] } `, `{"__proto__":{},"x":[true,false,null]}`},
	} {
		value, err := Decode([]byte(row.read))
		if err != nil {
			t.Fatalf("%s: %v", row.read, err)
		}
		if got := string(Compact(value)); got != row.written {
			t.Errorf("%s: %s, want %s", row.read, got, row.written)
		}
	}
}

func TestHalfOfAPairIsFoundInWhatIsSpelled(t *testing.T) {
	for text, halved := range map[string]bool{
		`"a\ud83d"`:      true,
		`{"\udc00":1}`:   true,
		`["\\\ud83d"]`:   true,
		`"\ud83d\ude00"`: false,
		`"\\ud83d"`:      false,
		`"\u0001"`:       false,
		`{}`:             false,
	} {
		value, err := Decode([]byte(text))
		if err != nil || Halved(Compact(value)) != halved {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestIndentedMatchesTheTwoSpaceForm(t *testing.T) {
	value := New(Pair{"a", []any{}}, Pair{"b", New()}, Pair{"c", []any{1.0, New(Pair{"d", nil})}})
	want := "{\n  \"a\": [],\n  \"b\": {},\n  \"c\": [\n    1,\n    {\n      \"d\": null\n    }\n  ]\n}"
	if got := string(Indented(value)); got != want {
		t.Fatalf("%s", got)
	}
}
