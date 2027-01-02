//go:build !darwin && !linux

package profile

import "testing"

func TestProfileUnsupportedPlatformRefusesWithoutIO(t *testing.T) {
	binding := Binding{
		ProfileID: "Selected",
		Root:      "/profiles/selected",
		Device:    7,
		Inode:     3,
	}
	q, err := Qualify(binding)
	if q != nil {
		t.Fatal("unsupported platform returned a qualification")
	}
	requireProfileFailure(t, err, Unsupported)
	q, err = Qualify(Binding{})
	if q != nil {
		t.Fatal("invalid binding returned a qualification")
	}
	requireProfileFailure(t, err, Invalid)
}
