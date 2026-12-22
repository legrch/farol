package updater

import (
	"errors"
	"testing"
)

// Only the caller's predicate, asked for the bare value, keeps a foreign value
// certain; without one no value is a sentinel.
func TestFailAsksInterruptedForABareValue(t *testing.T) {
	sentinel, other := errors.New("sentinel"), errors.New("other")
	is := func(err error) bool { return err == sentinel }
	for _, c := range []struct {
		name        string
		interrupted func(error) bool
		err         error
		want        bool
	}{
		{"sentinel", is, sentinel, false},
		{"other", is, other, true},
		{"joined", is, errors.Join(sentinel), true},
		{"no-predicate", nil, sentinel, true},
	} {
		for _, err := range []error{Fail(c.interrupted, false, c.err), Join(c.interrupted, false, c.err)} {
			var f *Failure
			if !errors.As(err, &f) || f.Uncertain() != c.want || !errors.Is(err, c.err) {
				t.Fatalf("%s: %#v", c.name, err)
			}
		}
	}
	if Join(is, true, nil) != nil {
		t.Fatal("join without a cause")
	}
}
