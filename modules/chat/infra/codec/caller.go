package codec

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/legrch/farol/modules/chat/app/ports/peer"
)

func (Lifecycle) Object(arguments string) bool {
	var value map[string]json.RawMessage
	return json.Unmarshal([]byte(arguments), &value) == nil && value != nil
}

// CallerIdentity preserves the existing external call prefix and tag contract:
// sorted keys, escaped as JSON.stringify escapes them.
func (Lifecycle) CallerIdentity(scope peer.CallerScope) []byte {
	return []byte(`{"rootTurnId":` + callerJSONString(scope.RootTurnID) + `,"sessionId":` + callerJSONString(scope.SessionID) + `,"threadId":` + callerJSONString(scope.ThreadID) + `,"turnId":` + callerJSONString(scope.TurnID) + `}`)
}

func (Lifecycle) CallerOutput(raw []byte) (string, bool) {
	if !json.Valid(raw) || !callerUnicode(raw) {
		return "", false
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	if output, ok := value.(string); ok {
		return output, true
	}
	parts, valid := value.([]any)
	if !valid {
		return "", false
	}
	texts := make([]string, 0, len(parts))
	for _, part := range parts {
		p, valid := part.(map[string]any)
		if !valid {
			return "", false
		}
		kind, _ := p["type"].(string)
		text, valid := p["text"].(string)
		if !valid || (kind != "input_text" && kind != "output_text" && kind != "text") {
			return "", false
		}
		texts = append(texts, text)
	}
	return strings.Join(texts, "\n"), true
}

// encoding/json replaces lone UTF-16 surrogates. Reject that lossy boundary
// instead of claiming a receipt for output bytes that the caller did not send.
func callerUnicode(raw []byte) bool {
	for n := 0; n < len(raw); n++ {
		if raw[n] != '\\' {
			continue
		}
		n++
		if n >= len(raw) {
			return false
		}
		if raw[n] != 'u' {
			continue
		}
		if n+4 >= len(raw) {
			return false
		}
		v, err := strconv.ParseUint(string(raw[n+1:n+5]), 16, 16)
		if err != nil {
			return false
		}
		n += 4
		if v >= 0xdc00 && v <= 0xdfff {
			return false
		}
		if v >= 0xd800 && v <= 0xdbff {
			if n+6 >= len(raw) || raw[n+1] != '\\' || raw[n+2] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(raw[n+3:n+7]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			n += 6
		}
	}
	return true
}

// Match the existing canonicalJson/JSON.stringify identity bytes. Go's HTML
// and U+2028/U+2029 escapes differ; decode only those generated escapes, never
// a caller's literal backslash-u sequence.
func callerJSONString(value string) string {
	raw, _ := json.Marshal(value)
	var out strings.Builder
	for n := 0; n < len(raw); n++ {
		if raw[n] == '\\' && n+1 < len(raw) {
			if raw[n+1] == 'u' && n+5 < len(raw) {
				hex := string(raw[n+2 : n+6])
				switch hex {
				case "003c", "003e", "0026", "2028", "2029":
					v, _ := strconv.ParseUint(hex, 16, 16)
					out.WriteRune(rune(v))
					n += 5
					continue
				}
			}
			out.WriteByte(raw[n])
			n++
			out.WriteByte(raw[n])
			continue
		}
		out.WriteByte(raw[n])
	}
	return out.String()
}
