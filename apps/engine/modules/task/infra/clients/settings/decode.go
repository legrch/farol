// Package settings supplies strict, bounded saved-fact decoding.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const maxBytes = 1 << 20
const maxNodes = 65536
const maxDepth = 128

var errInvalid = errors.New("invalid Task current settings JSON")

type JSONDecoder struct{}

func (JSONDecoder) Decode(raw []byte) (clientport.TaskCurrentSettingsFacts, error) {
	var empty clientport.TaskCurrentSettingsFacts
	if len(raw) > maxBytes || !utf8.Valid(raw) || !json.Valid(raw) || !codec.Paired(raw) {
		return empty, errInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	nodes := 0
	v, err := readValue(d, 0, &nodes)
	if err != nil {
		return empty, errInvalid
	}
	if _, err := d.Token(); err != io.EOF {
		return empty, errInvalid
	}
	return facts(v)
}

func readValue(d *json.Decoder, depth int, nodes *int) (any, error) {
	*nodes++
	if depth > maxDepth || *nodes > maxNodes {
		return nil, errInvalid
	}
	token, err := d.Token()
	if err != nil {
		return nil, errInvalid
	}
	switch v := token.(type) {
	case nil, bool, string:
		return v, nil
	case json.Number:
		return v, nil
	case json.Delim:
		switch v {
		case '{':
			o := map[string]any{}
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return nil, errInvalid
				}
				name, ok := key.(string)
				if !ok {
					return nil, errInvalid
				}
				if _, exists := o[name]; exists {
					return nil, errInvalid
				}
				value, err := readValue(d, depth+1, nodes)
				if err != nil {
					return nil, err
				}
				o[name] = value
			}
			end, err := d.Token()
			if err != nil || end != json.Delim('}') {
				return nil, errInvalid
			}
			return o, nil
		case '[':
			a := []any{}
			for d.More() {
				value, err := readValue(d, depth+1, nodes)
				if err != nil {
					return nil, err
				}
				a = append(a, value)
			}
			end, err := d.Token()
			if err != nil || end != json.Delim(']') {
				return nil, errInvalid
			}
			return a, nil
		}
	}
	return nil, errInvalid
}

// Normalize decimal coefficients/exponents without expanding large exponents or
// rounding through a float. This also keeps 1, 1.0 and 1e0 equal as JSON values.
func number(n json.Number) task.SettingsNumber {
	s := string(n)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign = "-"
		s = s[1:]
	}
	exponent := new(big.Int)
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		exponent.SetString(s[i+1:], 10)
		s = s[:i]
	}
	if i := strings.IndexByte(s, '.'); i >= 0 {
		exponent.Sub(exponent, big.NewInt(int64(len(s)-i-1)))
		s = s[:i] + s[i+1:]
	}
	s = strings.TrimLeft(s, "0")
	if s == "" {
		return "0e0"
	}
	trimmed := strings.TrimRight(s, "0")
	exponent.Add(exponent, big.NewInt(int64(len(s)-len(trimmed))))
	return task.SettingsNumber(sign + trimmed + "e" + exponent.String())
}

func value(v any) any {
	switch x := v.(type) {
	case json.Number:
		return number(x)
	case map[string]any:
		o := make(map[string]any, len(x))
		for k, v := range x {
			o[k] = value(v)
		}
		return o
	case []any:
		a := make([]any, len(x))
		for i, v := range x {
			a[i] = value(v)
		}
		return a
	default:
		return x
	}
}
