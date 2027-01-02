package document

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestDecodeRefusesWhatJSONParseRefuses(t *testing.T) {
	for _, text := range []string{"", "{", "[1,]", `{"a":1,}`, `{a:1}`, "01", "1.", ".1", "+1", "1e", "tru", "{} {}",
		"\"\n\"", `"\x"`, `"\u12"`, "\ufeff{}", `{"a" 1}`, "NaN"} {
		if _, err := Decode([]byte(text)); !errors.Is(err, domain.ErrDocumentSyntax) {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestReplacedCountsAsTheWHATWGDecoderDoes(t *testing.T) {
	const bad = "\uFFFD"
	for _, row := range []struct {
		read string
		want string
	}{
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
