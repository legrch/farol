package selection

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"unicode/utf16"
)

const maxSafeInteger = 1<<53 - 1

// decode reads exactly one JSON value. Numbers keep their spelling, so a number
// no field needs cannot fail the document.
func decode(data []byte) (any, bool) {
	if !json.Valid(data) {
		return nil, false
	}
	reader := json.NewDecoder(bytes.NewReader(data))
	reader.UseNumber()
	var value any
	err := reader.Decode(&value)
	return value, err == nil
}

// whole is a JSON number with an integral value that JavaScript holds exactly,
// however it is spelled: the desktop has always taken 10, 10.0 and 1e1 alike.
func whole(value any) (int64, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	parsed, err := strconv.ParseFloat(number.String(), 64)
	if err != nil || parsed != math.Trunc(parsed) || math.Abs(parsed) > maxSafeInteger {
		return 0, false
	}
	return int64(parsed), true
}

// exactly reports whether an object has these keys and no other.
func exactly(object map[string]any, keys []string) bool {
	if len(object) != len(keys) {
		return false
	}
	for _, key := range keys {
		if _, ok := object[key]; !ok {
			return false
		}
	}
	return true
}

// units is the length the desktop has always bounded: UTF-16 code units.
func units(text string) int {
	length := 0
	for _, char := range text {
		length += utf16.RuneLen(char)
	}
	return length
}
