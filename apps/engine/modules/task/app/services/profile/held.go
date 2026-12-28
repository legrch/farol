package profile

// Held reads what composition's holder retains. An absent holder retains
// nothing.
func Held[H, V any](holder *H, read func(*H) V) (held V) {
	if holder != nil {
		held = read(holder)
	}
	return held
}
