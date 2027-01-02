package config

import (
	"strconv"
	"strings"
)

type token struct {
	start  int
	end    int
	kind   byte
	triple bool
	closed bool
}

func lineEnd(s string, start int) int {
	n := strings.IndexByte(s[start:], '\n')
	if n < 0 {
		n = len(s) - start
	}
	end := start + n
	if end > start && s[end-1] == '\r' {
		end--
	}
	return end
}

func quoted(s string, start int) token {
	quote := s[start]
	delimiter := string(quote)
	if strings.HasPrefix(s[start:], strings.Repeat(delimiter, 3)) {
		delimiter = strings.Repeat(delimiter, 3)
	}
	t := token{
		start:  start,
		kind:   's',
		triple: len(delimiter) == 3,
	}
	for i := start + len(delimiter); i < len(s); i++ {
		if !t.triple && s[i] == '\n' {
			break
		}
		if quote == '"' && s[i] == '\\' {
			if !t.triple && i+1 < len(s) && s[i+1] == '\n' {
				break
			}
			i++
		} else if strings.HasPrefix(s[i:], delimiter) {
			t.closed = true
			t.end = i + len(delimiter)
			if t.triple {
				for t.end < len(s) && t.end < i+5 && s[t.end] == quote {
					t.end++
				}
			}
			return t
		}
	}
	t.end = len(s)
	if !t.triple {
		t.end = lineEnd(s, start)
	}
	return t
}

func bare(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// The scanner records offsets only. A broken string consumes its line, or
// all remaining bytes for a triple opener, so its body never becomes a key.
func scan(s string) []token {
	var tokens []token
	for i := 0; i < len(s); {
		c := s[i]
		t := token{
			start: i,
			end:   i + 1,
			kind:  c,
		}
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			i++
			continue
		case c == '#':
			t.end = lineEnd(s, i)
		case c == '"' || c == '\'':
			t = quoted(s, i)
		case bare(c):
			t.kind = 'b'
			for t.end < len(s) && bare(s[t.end]) {
				t.end++
			}
		}
		tokens = append(tokens, t)
		i = t.end
	}
	return tokens
}

func (t token) key(text string) string {
	raw := text[t.start:t.end]
	if t.kind == 'b' {
		return raw
	}
	if t.kind != 's' || t.triple || !t.closed {
		return ""
	}
	body := raw[1 : len(raw)-1]
	if raw[0] == '\'' {
		return body
	}
	var out strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' || i+1 == len(body) {
			out.WriteByte(body[i])
			continue
		}
		i++
		c := body[i]
		if c == 'x' || c == 'u' || c == 'U' {
			var n int
			switch c {
			case 'x':
				n = 2
			case 'u':
				n = 4
			case 'U':
				n = 8
			}
			if end := i + 1 + n; end <= len(body) {
				if code, err := strconv.ParseUint(body[i+1:end], 16, 32); err == nil {
					if code <= 0x10ffff {
						out.WriteRune(rune(code))
					}
					i += n
					continue
				}
			}
		}
		if at := strings.IndexByte("btnfr", c); at >= 0 {
			c = "\b\t\n\f\r"[at]
		}
		out.WriteByte(c)
	}
	return out.String()
}
