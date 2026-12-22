//go:build !darwin && !linux

package stage

import "github.com/legrch/farol/pkg/profile"

func duplicateDescriptor(*profile.Qualified) (int, profile.Root, error) {
	return -1, profile.Root{}, profile.Fail(profile.Unsupported)
}
func closeDescriptor(int) error { return profile.Fail(profile.Unsupported) }
