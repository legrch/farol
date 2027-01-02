package server

import "testing"

func TestIssuesAreSpelledAsTheLibrarySpellsThem(t *testing.T) {
	check := shape(required("name", plain("string")), optional("theme", choice("light", "dark")), optional("sizes", list(plain("string"))))
	got := spelled(check([]byte(`{"theme":"blue","sizes":["a",5]}`), []string{`"params"`}))
	const wanted = `[
  {
    "expected": "string",
    "code": "invalid_type",
    "path": [
      "params",
      "name"
    ],
    "message": "Invalid input: expected string, received undefined"
  },
  {
    "code": "invalid_value",
    "values": [
      "light",
      "dark"
    ],
    "path": [
      "params",
      "theme"
    ],
    "message": "Invalid option: expected one of \"light\"|\"dark\""
  },
  {
    "expected": "string",
    "code": "invalid_type",
    "path": [
      "params",
      "sizes",
      1
    ],
    "message": "Invalid input: expected string, received number"
  }
]`
	if got != wanted {
		t.Fatal(got)
	}
}

func TestSchemasNameTheKindTheyGot(t *testing.T) {
	for in, kind := range map[string]string{
		"":     "undefined",
		"null": "null",
		"true": "boolean",
		"-1":   "number",
		`"a"`:  "string",
		"[]":   "array",
	} {
		for name, check := range map[string]schema{
			"object": shape(),
			"record": record(nil),
		} {
			found := check([]byte(in), nil)
			if len(found) != 1 || found[0].message != "Invalid input: expected "+name+", received "+kind {
				t.Error(in, name, found)
			}
		}
	}
	if found := both(shape(), record(nil))([]byte("5"), nil); len(found) != 2 {
		t.Error(found)
	}
	if found := list(plain("string"))([]byte("{}"), nil); len(found) != 1 || found[0].expected != "array" {
		t.Error(found)
	}
}

// The members of a record are looked into in the order the client wrote them.
func TestARecordKeepsItsOrder(t *testing.T) {
	found := record(plain("string"))([]byte(`{"z":1,"m":"x","a":2,"b":{"z":[1]}}`), nil)
	if len(found) != 3 || found[0].path[0] != `"z"` || found[1].path[0] != `"a"` || found[2].path[0] != `"b"` {
		t.Fatal(found)
	}
}
