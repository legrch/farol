// Package uuid holds the one predicate for a version 4 UUID in its lowercase
// text form. Other UUID grammars stay with their owners.
package uuid

// size is the length of the text form.
const size = 36

// V4 reports whether s is 8-4-4-4-12 lowercase hexadecimal ASCII bytes with
// version 4 and the RFC 4122 variant.
func V4(s string) bool {
	if len(s) != size {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		case 14:
			if c != '4' {
				return false
			}
		case 19:
			if c != '8' && c != '9' && c != 'a' && c != 'b' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
	}
	return true
}
