package document

import "testing"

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

func TestPairOfMakesAMember(t *testing.T) {
	if got := string(Compact(New(PairOf("a", "b")))); got != `{"a":"b"}` {
		t.Fatal(got)
	}
}
