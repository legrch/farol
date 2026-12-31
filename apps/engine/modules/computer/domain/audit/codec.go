package audit

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

const safeInteger = 1<<53 - 1

var (
	uuidPattern  = regexp.MustCompile(`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)
	identPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	kinds        = set(kindList)
)

func set(list string) map[string]bool {
	values := map[string]bool{}
	for _, value := range strings.Fields(list) {
		values[value] = true
	}
	return values
}

// object is a JSON object whose keys are read one by one: a stored shape is
// closed, and a key present with null differs from an absent one.
type object map[string]json.RawMessage

func members(raw json.RawMessage) (object, bool) {
	var value object
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil || value == nil {
		return nil, false
	}
	return value, true
}

// closed reports that every required key is present and no other than these and
// the optional ones.
func (o object) closed(required []string, optional ...string) bool {
	found := 0
	for _, key := range required {
		if _, ok := o[key]; !ok {
			return false
		}
		found++
	}
	for _, key := range optional {
		if _, ok := o[key]; ok {
			found++
		}
	}
	return found == len(o)
}

func null(raw json.RawMessage) bool {
	return string(raw) == "null"
}

func text(raw json.RawMessage) (string, bool) {
	var value string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	return value, true
}

func boolean(raw json.RawMessage) (bool, bool) {
	switch string(raw) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

// integer is a whole number a double holds exactly.
func integer(raw json.RawMessage, low, high int64) (int64, bool) {
	value, err := strconv.ParseFloat(string(raw), 64)
	if err != nil || value != math.Trunc(value) || value < float64(low) || value > float64(high) {
		return 0, false
	}
	return int64(value), true
}

func count(raw json.RawMessage) (int64, bool) {
	return integer(raw, 0, safeInteger)
}

func one(raw json.RawMessage, values ...string) (string, bool) {
	value, ok := text(raw)
	if !ok {
		return "", false
	}
	for _, allowed := range values {
		if value == allowed {
			return value, true
		}
	}
	return "", false
}

func matching(raw json.RawMessage, pattern *regexp.Regexp) (string, bool) {
	value, ok := text(raw)
	return value, ok && pattern.MatchString(value)
}

// sha reads a text that is a SHA-256 digest.
func sha(raw json.RawMessage) (string, bool) {
	value, ok := text(raw)
	return value, ok && digest.Valid(value)
}

// field reads an optional key into out, and fails only for a present one that
// does not parse.
func field[T any](o object, key string, out **T, parse func(json.RawMessage) (T, bool)) bool {
	raw, present := o[key]
	if !present {
		return true
	}
	value, ok := parse(raw)
	if ok {
		*out = &value
	}
	return ok
}

// nullable reads a required key that may be null.
func nullable[T any](raw json.RawMessage, out **T, parse func(json.RawMessage) (T, bool)) bool {
	if null(raw) {
		return true
	}
	value, ok := parse(raw)
	if ok {
		*out = &value
	}
	return ok
}
