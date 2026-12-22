//go:build !darwin && !linux

package profile

// Other platforms never substitute a lexical path or a weaker producer.
func qualifyNative(Binding) (*Qualified, error) {
	return nil, Fail(Unsupported)
}
