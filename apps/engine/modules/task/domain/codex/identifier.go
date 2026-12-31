package codex

// Identifier reports an identifier of Codex in the shape a handed off task
// accepts: 1 to 120 of a-z, A-Z, 0-9, "_" and "-".
func Identifier(s string) bool {
	if len(s) == 0 || len(s) > 120 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}
