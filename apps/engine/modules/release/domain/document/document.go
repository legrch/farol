// Package document reads the JSON that the desktop and the engine share, by the
// rules of the desktop's own reader.
package document

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"unicode/utf16"
)

const maxSafeInteger = 1<<53 - 1

// Decode reads exactly one JSON value. Numbers keep their spelling, so a number
// no field needs cannot fail the document.
func Decode(data []byte) (any, bool) {
	if !json.Valid(data) {
		return nil, false
	}
	reader := json.NewDecoder(bytes.NewReader(data))
	reader.UseNumber()
	var value any
	err := reader.Decode(&value)
	return value, err == nil
}

// Whole is a JSON number with an integral value that JavaScript holds exactly,
// however it is spelled: the desktop has always taken 10, 10.0 and 1e1 alike.
func Whole(value any) (int64, bool) {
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

// Exactly reports whether an object has these keys and no other.
func Exactly(object map[string]any, keys []string) bool {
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

// Units is the length the desktop has always bounded: UTF-16 code units.
func Units(text string) int {
	length := 0
	for _, char := range text {
		length += utf16.RuneLen(char)
	}
	return length
}
