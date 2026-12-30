package conversation

import (
	"slices"
	"testing"
	"unicode/utf8"
)

// Lone surrogates as a Go string holds them.
const (
	high = "\xed\xa0\xbd" // U+D83D
	low  = "\xed\xb8\x80" // U+DE00
)

func TestLengthCountsCodePointsAndALoneSurrogateAsOne(t *testing.T) {
	for _, c := range []struct {
		text  string
		count int
	}{
		{"", 0}, {"ab", 2}, {"é任", 2}, {"\U0001F600", 1}, {high, 1}, {low, 1}, {"a" + high + "b", 3},
		{low + high, 2}, {high + high, 2}, {high + "x" + low, 3}, {"\uFFFD", 1}, {"\uD7FF\uE000", 2},
	} {
		if count, ok := length(c.text); !ok || count != c.count {
			t.Errorf("%q: %d %v, want %d", c.text, count, ok, c.count)
		}
	}
}

func TestLengthRefusesBytesNoJavaScriptStringHolds(t *testing.T) {
	for _, text := range []string{"\xff", "a\x80", "\xed\xa0", "\xc0\xaf", "\xf4\x90\x80\x80", high + low} {
		if count, ok := length(text); ok {
			t.Errorf("%q counted %d", text, count)
		}
	}
}

func TestBounded(t *testing.T) {
	if bounded("", 2) || !bounded("a", 2) || !bounded(high+"a", 2) || bounded("abc", 2) || bounded("\xff", 2) {
		t.Fatal("bounds")
	}
}

// The set is String.prototype.trim's, read from the engine that reads the file.
func TestTrimRemovesWhatJavaScriptTrims(t *testing.T) {
	javascript := []rune{
		0x9, 0xa, 0xb, 0xc, 0xd, 0x20, 0xa0, 0x1680, 0x2000, 0x2001, 0x2002, 0x2003, 0x2004, 0x2005,
		0x2006, 0x2007, 0x2008, 0x2009, 0x200a, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff,
	}
	var removed []rune
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if utf8.ValidRune(r) && trim(string(r)) == "" {
			removed = append(removed, r)
		}
	}
	if !slices.Equal(removed, javascript) {
		t.Fatalf("%x", removed)
	}
	if got := trim(" \ufeff" + high + " x " + low + "\u2028"); got != high+" x "+low {
		t.Fatalf("%q", got)
	}
}
