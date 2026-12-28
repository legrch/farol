package selection

// Current is the selected read of a runtime that is still open. An absent or
// withdrawn runtime has none, and a nil Service refuses every read.
func Current[H any](runtime *H, state func(*H) (closed bool, read *Service)) *Service {
	if runtime == nil {
		return nil
	}
	closed, read := state(runtime)
	if closed {
		return nil
	}
	return read
}
