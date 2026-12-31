package identity

// VerificationState discloses only the current socket binding.
type VerificationState struct {
	Binding Binding
}

// Valid reports whether the disclosed binding is valid.
func (s VerificationState) Valid() bool {
	return s.Binding.Valid()
}
