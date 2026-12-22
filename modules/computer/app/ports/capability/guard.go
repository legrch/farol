package capability

// ConnectorRevocation is the negative authority of one connector host guard.
// Close makes the guard refuse every later currentness check; it performs no
// IO, cannot fail and is safe to repeat. Closing a slot calls it before any
// shutdown IO.
type ConnectorRevocation interface {
	Close()
}
