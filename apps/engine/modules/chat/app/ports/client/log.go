package client

// Log takes fixed, content-free words about an effect that failed after its
// answer was already decided.
type Log interface {
	Println(...any)
}
