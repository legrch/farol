package journal

import "testing"

func TestValid(t *testing.T) {
	cases := []struct {
		name string
		in   Identity
		want bool
	}{
		{"all set", Identity{
			Device:   1,
			Inode:    2,
			OwnerUID: 501,
		}, true},
		{"owner zero", Identity{
			Device: 1,
			Inode:  2,
		}, true},
		{"zero value", Identity{}, false},
		{"device zero", Identity{
			Inode:    2,
			OwnerUID: 501,
		}, false},
		{"inode zero", Identity{
			Device:   1,
			OwnerUID: 501,
		}, false},
		{"owner only", Identity{OwnerUID: 501}, false},
		{"maximum", Identity{
			Device:   ^uint64(0),
			Inode:    ^uint64(0),
			OwnerUID: ^uint32(0),
		}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.in.Valid(); got != c.want {
				t.Fatalf("Valid(%+v) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

// TestMatchesRetiredCopies pins the predicate that four chat packages carried
// as private copies: Device and Inode nonzero.
func TestMatchesRetiredCopies(t *testing.T) {
	values := []uint64{0, 1, 7, ^uint64(0)}
	owners := []uint32{0, 501}
	for _, d := range values {
		for _, i := range values {
			for _, o := range owners {
				a := Identity{
					Device:   d,
					Inode:    i,
					OwnerUID: o,
				}
				if got, want := a.Valid(), a.Device != 0 && a.Inode != 0; got != want {
					t.Fatalf("Valid(%+v) = %v, retired = %v", a, got, want)
				}
			}
		}
	}
}
