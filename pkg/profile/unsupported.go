//go:build !darwin && !linux

package profile

// Other platforms never substitute a lexical path or a weaker producer.
func qualifyNative(Binding) (*Qualified, error) {
	return nil, Fail(Unsupported)
}

// Opened is the profile of one state directory.
type Opened struct {
	Binding   Binding
	Create    bool
	Mutations bool
}

// Open, OpenExisting, Admit and Recorded have no producer here.
func Open(string, string) (Opened, error)         { return Opened{}, Fail(Unsupported) }
func OpenExisting(string, string) (Opened, error) { return Opened{}, Fail(Unsupported) }
func Admit(Binding, string) error                 { return Fail(Unsupported) }
func Recorded(string) string                      { return "" }
func NewID() string                               { return "" }
