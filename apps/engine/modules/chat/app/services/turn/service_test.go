package turn

import "testing"

// A missing dependency would only show at the first admission, after its operation
// was spent.
func TestNewRefusesAMissingDependency(t *testing.T) {
	whole := newRegistry(t).parts
	for name, drop := range map[string]func(*Dependencies){
		"conversations": func(d *Dependencies) { d.Conversations = nil },
		"profile":       func(d *Dependencies) { d.ProfileID = "" },
		"backend":       func(d *Dependencies) { d.BackendGeneration = "" },
		"owner":         func(d *Dependencies) { d.OwnerID = "" },
		"resolver":      func(d *Dependencies) { d.Resolver = nil },
		"owners":        func(d *Dependencies) { d.Owners = nil },
		"consent":       func(d *Dependencies) { d.Consent = nil },
		"clock":         func(d *Dependencies) { d.Clock = nil },
		"new id":        func(d *Dependencies) { d.NewID = nil },
		"gate":          func(d *Dependencies) { d.Gate = nil },
	} {
		parts := whole
		drop(&parts)
		if s, err := New(parts); s != nil || err != errDependencies {
			t.Fatal(name, s, err)
		}
	}
}
