package codec

import "testing"

// The expected text is what Node's JSON.stringify answers for each value.
func TestQuoteSpellsAsJSONStringify(t *testing.T) {
	for _, c := range []struct {
		text string
		want string
	}{
		{"", `""`},
		{"plain", `"plain"`},
		{`say "a\b"`, `"say \"a\\b\""`},
		{"\b\f\n\r\t\x00\x1f", `"\b\f\n\r\t\u0000\u001f"`},
		{"\x0b\x7f", "\"\\u000b\x7f\""},
		{"<a & b>", `"<a & b>"`},
		{"line\u2028paragraph\u2029", "\"line\u2028paragraph\u2029\""},
		{"é€𝄞\ufffd", "\"é€𝄞\ufffd\""},
	} {
		for name, quote := range map[string]func([]byte, string) []byte{
			"Quote":      Quote,
			"QuoteUTF16": QuoteUTF16,
		} {
			if got := string(quote(nil, c.text)); got != c.want {
				t.Errorf("%s(%q) = %s, want %s", name, c.text, got, c.want)
			}
		}
	}
	if got := string(Quote([]byte("a:"), "b")); got != `a:"b"` {
		t.Error("what was there is lost", got)
	}
}

// The two differ only on bytes that are not UTF-8.
func TestBytesThatAreNotUTF8(t *testing.T) {
	for _, c := range []struct {
		text     string
		replaced string
		kept     string
	}{
		// Halves of a surrogate pair, in their three-byte form.
		{"\xed\xa0\x80", "\"\ufffd\ufffd\ufffd\"", `"\ud800"`},
		{"a\xed\xbf\xbfb", "\"a\ufffd\ufffd\ufffdb\"", `"a\udfffb"`},
		// No half of a pair: a byte out of range and a sequence cut short.
		{"\xed\xc0\x80", "\"\ufffd\ufffd\ufffd\"", "\"\xed\xc0\x80\""},
		{"\xed\xa0A", "\"\ufffd\ufffdA\"", "\"\xed\xa0A\""},
		{"\xed\xa0", "\"\ufffd\ufffd\"", "\"\xed\xa0\""},
		{"\xff", "\"\ufffd\"", "\"\xff\""},
	} {
		if got := string(Quote(nil, c.text)); got != c.replaced {
			t.Errorf("Quote(%q) = %q, want %q", c.text, got, c.replaced)
		}
		if got := string(QuoteUTF16(nil, c.text)); got != c.kept {
			t.Errorf("QuoteUTF16(%q) = %q, want %q", c.text, got, c.kept)
		}
	}
}
