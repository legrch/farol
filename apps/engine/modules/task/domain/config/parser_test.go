package config

import (
	"strings"
	"testing"
)

func TestScanner(t *testing.T) {
	for _, raw := range []string{`"a\"b"`, `'a\'`, "\"\"\"x\n\"y\"\n\"\"\"", "'''x\n\"y\"\n'''", `"""a""""`, `"""a\"""b"""`} {
		got := scan(raw + " ")[0]
		if !got.closed || got.end != len(raw) {
			t.Errorf("%q: %+v", raw, got)
		}
	}
	for _, newline := range []string{"\r\n", "\n"} {
		for _, tail := range []string{"", "\\"} {
			input := "a = \"open" + tail + newline + "b = 1"
			tokens := scan(input)
			if tokens[2].closed || tokens[2].end != len("a = \"open"+tail) || tokens[4].key(input) != "b" {
				t.Errorf("%q %+v", input, tokens)
			}
		}
	}
	for _, raw := range []string{"'''open\nb = 1", `"""open`} {
		if got := scan(raw)[0]; got.closed || got.end != len(raw) {
			t.Fatal(got)
		}
	}
	for input, want := range map[string]string{
		`a.b."c d" = { x = [1, 2] }`:   "a|.|b|.|\"c d\"|=|{|x|=|[|1|,|2|]|}",
		`note = "k = 1" # k = "x"`:     `note|=|"k = 1"|# k = "x"`,
		"# k = \"\"\"\nreal = \"v\"\n": `# k = """|real|=|"v"`,
	} {
		var spans []string
		for _, tok := range scan(input) {
			if tok.kind != '\n' {
				spans = append(spans, input[tok.start:tok.end])
			}
		}
		if strings.Join(spans, "|") != want {
			t.Errorf("got %q want %q", strings.Join(spans, "|"), want)
		}
	}
	if raw := `"a\u005fb\tc"`; scan(raw)[0].key(raw) != "a_b\tc" || lineEnd("ab\r\ncd", 0) != 2 {
		t.Fatal("escaped key or CRLF")
	}
}
