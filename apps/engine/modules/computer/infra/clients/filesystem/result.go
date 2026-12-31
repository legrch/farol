package filesystem

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// searchExcerpt is up to searchLineRunes characters of a line around its match,
// and copies no more of the line than that.
func searchExcerpt(line []byte, startByte, endByte int) (string, bool) {
	length := utf8.RuneCount(line)
	start, end := utf8.RuneCount(line[:startByte]), utf8.RuneCount(line[:endByte])
	begin := 0
	if length > searchLineRunes && end > searchLineRunes {
		begin = min(start-min(start, searchLineRunes/4), length-searchLineRunes)
	}
	for range begin {
		_, size := utf8.DecodeRune(line)
		line = line[size:]
	}
	var excerpt strings.Builder
	for taken := 0; taken < searchLineRunes && len(line) != 0; taken++ {
		r, size := utf8.DecodeRune(line)
		line = line[size:]
		if r != '\t' && (r < 32 || r == 127) {
			r = '\uFFFD'
		}
		excerpt.WriteRune(r)
	}
	return excerpt.String(), length > searchLineRunes
}
func searchMatchBytes(match client.SearchMatch) int {
	value := struct {
		Line      uint64 `json:"line"`
		Path      string `json:"path"`
		Text      string `json:"text"`
		Truncated bool   `json:"truncated"`
	}{match.Line, match.Path, match.Text, match.Truncated}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	// Encode's final LF charges the match separator used by the active helper.
	_ = encoder.Encode(value)
	charge := encoded.Len()
	// encoding/json emits non-ASCII UTF-8; Python ensure_ascii expands each rune.
	for _, r := range match.Path + match.Text {
		if r > 127 && r != '\u2028' && r != '\u2029' {
			// encoding/json already escapes U+2028/U+2029 to six ASCII bytes.
			width := 6
			if r > 0xffff {
				width = 12
			}
			charge += width - utf8.RuneLen(r)
		}
	}
	return charge
}
