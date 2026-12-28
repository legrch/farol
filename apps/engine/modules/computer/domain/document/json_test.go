package document

import (
	"errors"
	"testing"
)

func TestDecodeThenCompactSpellsAsJSONStringifyDoes(t *testing.T) {
	for _, row := range []struct{ read, written string }{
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
		`"a\ud83d"`: true, `{"\udc00":1}`: true, `["\\\ud83d"]`: true,
		`"\ud83d\ude00"`: false, `"\\ud83d"`: false, `"\u0001"`: false, `{}`: false,
	} {
		value, err := Decode([]byte(text))
		if err != nil || Halved(Compact(value)) != halved {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestDecodeRefusesWhatJSONParseRefuses(t *testing.T) {
	for _, text := range []string{"", "{", "[1,]", `{"a":1,}`, `{a:1}`, "01", "1.", ".1", "+1", "1e", "tru", "{} {}",
		"\"\n\"", `"\x"`, `"\u12"`, "\ufeff{}", `{"a" 1}`, "NaN"} {
		if _, err := Decode([]byte(text)); !errors.Is(err, ErrSyntax) {
			t.Errorf("%q: %v", text, err)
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

func TestWithAndWithoutCopy(t *testing.T) {
	original := New(Pair{"a", New(Pair{"b", 1.0}, Pair{"c", "x"})}, Pair{"d", true})
	before := string(Compact(original))
	changed := original.With("a.b", uint64(2)).With("e.f", "new").Without("a.c").Without("missing.member")
	if got := string(Compact(changed)); got != `{"a":{"b":2},"d":true,"e":{"f":"new"}}` {
		t.Fatalf("%s", got)
	}
	if string(Compact(original)) != before {
		t.Fatal("the original was changed")
	}
	if changed.Count("a.b") != 2 || !changed.Flag("d") || changed.Text("e.f") != "new" ||
		changed.At("e") == nil || changed.Get("d.e") != nil || changed.List("a") != nil {
		t.Fatalf("%s", Compact(changed))
	}
	if !Same(changed, changed.With("d", true)) || Same(changed, original) {
		t.Fatal("sameness is by the written form")
	}
}

func TestReplacedCountsAsTheWHATWGDecoderDoes(t *testing.T) {
	const bad = "\uFFFD"
	for _, row := range []struct{ read, want string }{
		{"a\xe2\x82z", "a" + bad + "z"},
		{"\xff\xfe", bad + bad},
		{"\xc0\xaf", bad + bad},
		{"\xed\xa0\x80", bad + bad + bad},
		{"\xf4\x90\x80\x80", bad + bad + bad + bad},
		{"\xf0\x90\x80", bad},
		{"plain \u20ac", "plain \u20ac"},
	} {
		if got := string(Replaced([]byte(row.read))); got != row.want {
			t.Errorf("%q: %q, want %q", row.read, got, row.want)
		}
	}
}

// An Object shares no array with its builder or with its readers.
func TestAnObjectSharesNoArray(t *testing.T) {
	input := []any{[]any{"a"}, New(Pair{"k", []any{"b"}})}
	built := New(Pair{"x", input})
	added := New().With("y.z", input)
	want := `[["a"],{"k":["b"]}]`
	input[0].([]any)[0] = "written"
	input[1] = nil
	for _, object := range []*Object{built, added} {
		list := object.List("x")
		if list == nil {
			list = object.List("y.z")
		}
		list[0].([]any)[0] = "written"
		list[1].(*Object).List("k")[0] = "written"
		list[1] = nil
	}
	if got := string(Compact(built.Get("x"))); got != want {
		t.Fatal(got)
	}
	if got := string(Compact(added.Get("y.z"))); got != want {
		t.Fatal(got)
	}
	built.Keys()[0] = "written"
	if built.Keys()[0] != "x" {
		t.Fatal(built.Keys())
	}
}
