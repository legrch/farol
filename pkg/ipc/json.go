package ipc

import (
	"bytes"
	"encoding/json"
	"errors"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"io"
)

var ErrJSON = errors.New("invalid protocol JSON")

// ValidateJSON rejects duplicates, invalid UTF-8, depth overflow and trailing data.
func ValidateJSON(data []byte) error {
	if !wire.ValidUnicodeJSON(data) {
		return ErrJSON
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := value(d, 0); err != nil {
		return ErrJSON
	}
	if _, err := d.Token(); err != io.EOF {
		return ErrJSON
	}
	return nil
}

func value(d *json.Decoder, depth int) error {
	if depth > 32 {
		return ErrJSON
	}
	t, err := d.Token()
	if err != nil {
		return err
	}
	delim, ok := t.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		keys := make(map[string]bool)
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return err
			}
			s, ok := k.(string)
			if !ok || keys[s] {
				return ErrJSON
			}
			keys[s] = true
			if err := value(d, depth+1); err != nil {
				return err
			}
		}
	case '[':
		for d.More() {
			if err := value(d, depth+1); err != nil {
				return err
			}
		}
	default:
		return ErrJSON
	}
	end, err := d.Token()
	if err != nil {
		return err
	}
	if (delim == '{' && end != json.Delim('}')) || (delim == '[' && end != json.Delim(']')) {
		return ErrJSON
	}
	return nil
}

// Stringify writes v as JavaScript's JSON.stringify would, without a final
// newline, for files an older TypeScript version reads and compares byte for
// byte. encoding/json alone escapes <, > and & and the two line separators.
// It holds for text, booleans, integers, null and structs of those.
func Stringify(v any) ([]byte, error) {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return nil, err
	}
	encoded := bytes.TrimSuffix(text.Bytes(), []byte("\n"))
	plain := make([]byte, 0, len(encoded))
	for i := 0; i < len(encoded); i++ {
		if encoded[i] != '\\' {
			plain = append(plain, encoded[i])
			continue
		}
		// An escape is taken whole, so an escaped backslash never starts one.
		switch {
		case bytes.HasPrefix(encoded[i:], []byte(`\u2028`)):
			plain = append(plain, "\u2028"...)
			i += 5
		case bytes.HasPrefix(encoded[i:], []byte(`\u2029`)):
			plain = append(plain, "\u2029"...)
			i += 5
		default:
			plain = append(plain, encoded[i], encoded[i+1])
			i++
		}
	}
	return plain, nil
}
