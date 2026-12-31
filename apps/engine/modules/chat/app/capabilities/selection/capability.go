package selection

// Capability resolves task policies and model requests.
type Capability struct{}

// New returns the selection capability.
func New() *Capability {
	return &Capability{}
}
