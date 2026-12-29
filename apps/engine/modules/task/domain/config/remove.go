package config

import (
	"strconv"
	"strings"
)

const placeholder = "<redacted: Farol Model token>"
const withheld = "<withheld: text after an unterminated multi-line string>"
const key = "experimental_bearer_token"

// Clean changes only a well-bounded provider block in a historical backup.
func Clean(text string) (string, error) {
	_, r, err := regions(text)
	if err != nil || r == nil {
		return text, err
	}
	// A broken composite can consume the rest of the input. Keep the closing
	// comment and its preceding line break outside that input.
	body := strings.TrimSuffix(strings.TrimSuffix(text[r.start:r.closing], "\n"), "\r")
	return text[:r.start] + redact(body) + text[r.start+len(body):], nil
}

func redact(text string) string {
	ids := map[string]int{}
	tokens := scan(text)
	var out strings.Builder
	copied := 0
	for i, t := range tokens {
		if t.start < copied {
			continue
		}
		if t.triple && !t.closed {
			out.WriteString(text[copied:t.start])
			out.WriteString(withheld)
			return out.String()
		}
		if t.kind != '=' || i == 0 || i+1 == len(tokens) || tokens[i-1].key(text) != key {
			continue
		}
		value := tokens[i+1]
		if value.kind == '#' || value.kind == '\n' {
			continue
		}
		end := valueEnd(text, tokens[i+1:])
		raw := text[value.start:end]
		if ids[raw] == 0 {
			ids[raw] = len(ids) + 1
		}
		label := placeholder
		if id := ids[raw]; id > 1 {
			label = strings.TrimSuffix(label, ">") + " #" + strconv.Itoa(id) + ">"
		}
		out.WriteString(text[copied:value.start])
		out.WriteString("\"" + label + "\"")
		copied = end
	}
	return out.String() + text[copied:]
}

func valueEnd(text string, tokens []token) int {
	first := tokens[0]
	switch first.kind {
	case 's':
		return first.end
	case '[', '{':
		var stack []byte
		for _, t := range tokens {
			switch t.kind {
			case '[':
				stack = append(stack, ']')
			case '{':
				stack = append(stack, '}')
			case ']', '}':
				if len(stack) == 0 || stack[len(stack)-1] != t.kind {
					return len(text)
				}
				stack = stack[:len(stack)-1]
				if len(stack) == 0 {
					return t.end
				}
			}
		}
		return len(text)
	default:
		return lineEnd(text, first.start)
	}
}
