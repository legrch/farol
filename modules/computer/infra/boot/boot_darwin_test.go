//go:build darwin

package boot

import "testing"

// Reads this Mac's real kernel value; it changes nothing.
func TestKernelBootUUIDIsStableAndCanonicalizable(t *testing.T) {
	first, err := readKernelBootUUID()
	if err != nil {
		t.Fatal(err)
	}
	second, err := readKernelBootUUID()
	if err != nil || first != second {
		t.Fatal(first, second, err)
	}
	if _, err := canonical(first); err != nil {
		t.Fatal(first, err)
	}
}
