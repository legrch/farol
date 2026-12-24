package envelope

import "testing"

func TestUintReadsCanonicalDecimals(t *testing.T) {
	for value, want := range map[string]uint64{"0": 0, "7": 7, "18446744073709551615": 18446744073709551615, "": 0, "-1": 0, "x": 0} {
		if got := Uint(value); got != want {
			t.Fatalf("Uint(%q) = %d, want %d", value, got, want)
		}
	}
}
