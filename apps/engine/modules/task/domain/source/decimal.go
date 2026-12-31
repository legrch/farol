package source

import (
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The decoder emits coefficient/exponent tokens. Inspect their bounded decimal
// size before arithmetic: enormous exponents never expand or pass through float.
func safeNumber(v any) (int64, bool) {
	n, ok := v.(task.SettingsNumber)
	if !ok {
		return 0, false
	}
	s := string(n)
	negative := strings.HasPrefix(s, "-")
	if negative {
		s = s[1:]
	}
	i := strings.IndexByte(s, 'e')
	if i < 1 || strings.IndexByte(s[i+1:], 'e') >= 0 {
		return 0, false
	}
	coefficient, exponent := s[:i], s[i+1:]
	if len(coefficient) > 16 || !digits(coefficient) || len(exponent) < 1 || len(exponent) > 3 {
		return 0, false
	}
	e, err := strconv.Atoi(exponent)
	if err != nil || e < -16 || e > 16 {
		return 0, false
	}
	if e < 0 {
		count := -e
		if count >= len(coefficient) {
			if strings.Trim(coefficient, "0") != "" {
				return 0, false
			}
			return 0, true
		}
		if strings.Trim(coefficient[len(coefficient)-count:], "0") != "" {
			return 0, false
		}
		coefficient = coefficient[:len(coefficient)-count]
		e = 0
	}
	if len(coefficient)+e > 16 {
		return 0, false
	}
	value, err := strconv.ParseInt(coefficient, 10, 64)
	if err != nil {
		return 0, false
	}
	for range e {
		value *= 10
	}
	if value > MaxSafe {
		return 0, false
	}
	if negative {
		value = -value
	}
	return value, true
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func generation(s string) (int64, bool) {
	if len(s) > 16 || !digits(s) || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	n, e := strconv.ParseInt(s, 10, 64)
	return n, e == nil && n > 0 && n <= MaxSafe
}

func positive(v any) (int64, bool) {
	n, ok := safeNumber(v)
	return n, ok && n > 0
}
