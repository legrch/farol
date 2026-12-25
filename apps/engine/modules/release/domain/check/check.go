// Package check holds what every Go reader of a stored update record checks
// alike: the update codecs and the installer. The desktop reads the same files
// (apps/desktop/update/records.ts and record.ts), and no reader here may take a
// text that it refuses.
package check

import (
	"bytes"
	"encoding/json"
	"strconv"
	"unicode/utf8"
)

// Fits reports whether a text has min to max code points. That is how the
// desktop's schemas count (zod 4.6.5): neither bytes nor UTF-16 units.
func Fits(text string, min, max int) bool {
	n := utf8.RuneCountInString(text)
	return n >= min && n <= max
}

// Readable reports whether the bytes are UTF-8 and every escaped surrogate has
// its other half. Go's decoder replaces both faults without a word, and such a
// replacement must never change what a record says. The desktop refuses the
// first fault and takes the second; refusing both claims less.
func Readable(data []byte) bool {
	return utf8.Valid(data) && safeEscapes(data)
}

// RepeatedKey reports an object at any depth that names a key twice, however
// the key is spelled. Go's decoder keeps the last value without a word, so a
// damaged or forged record would say something no writer of ours wrote. The
// data has already decoded as one JSON value.
func RepeatedKey(data []byte) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	type frame struct {
		keys  map[string]bool // nil for an array
		value bool            // the next token of the object is a value
	}
	var open []frame
	for {
		token, err := d.Token()
		if err != nil {
			return len(open) > 0 // the end of the value, or a cut one
		}
		if token == json.Delim('}') || token == json.Delim(']') {
			open = open[:len(open)-1]
			continue
		}
		if n := len(open); n > 0 && open[n-1].keys != nil {
			top := &open[n-1]
			if !top.value {
				key, _ := token.(string)
				if top.keys[key] {
					return true
				}
				top.keys[key], top.value = true, true
				continue
			}
			top.value = false
		}
		switch token {
		case json.Delim('{'):
			open = append(open, frame{keys: map[string]bool{}})
		case json.Delim('['):
			open = append(open, frame{})
		}
	}
}

func safeEscapes(data []byte) bool {
	inside := false
	for i := 0; i < len(data); i++ {
		if data[i] == '"' {
			inside = !inside
		}
		if !inside || data[i] != '\\' || i+1 >= len(data) {
			continue
		}
		if data[i+1] != 'u' {
			i++
			continue
		}
		if i+6 > len(data) {
			return false
		}
		v, err := strconv.ParseUint(string(data[i+2:i+6]), 16, 16)
		if err != nil {
			return false
		}
		if v >= 0xd800 && v <= 0xdbff {
			if i+12 > len(data) || data[i+6] != '\\' || data[i+7] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(data[i+8:i+12]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 11
		} else {
			if v >= 0xdc00 && v <= 0xdfff {
				return false
			}
			i += 5
		}
	}
	return true
}
