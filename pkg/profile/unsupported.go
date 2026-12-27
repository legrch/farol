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

// Opening and admitting a state directory's profile have no producer here.
func Open(string, string) (Opened, error)         { return Opened{}, Fail(Unsupported) }
func OpenExisting(string, string) (Opened, error) { return Opened{}, Fail(Unsupported) }
func Admit(Binding) error                         { return Fail(Unsupported) }
func AdmitHome(string) error                      { return Fail(Unsupported) }
func RefuseNewer(string) error                    { return Fail(Unsupported) }
func ValidNewID(string) bool                      { return false }
func Recorded(string) string                      { return "" }
func NewID() string                               { return "" }
