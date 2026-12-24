package envelope

import "strconv"

// Uint reads a decimal the wire schema already validated as canonical and in
// range. It promises nothing for any other text: validate first.
func Uint(value string) uint64 {
	parsed, _ := strconv.ParseUint(value, 10, 64)
	return parsed
}
