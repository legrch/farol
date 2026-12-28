package child

import "github.com/legrch/farol/pkg/profile"

// Owed asks unfinished of the profile's Task child, when it is called. A child
// that cannot be named owes nothing.
func Owed(child Child, unfinished func(profile.Root) bool) func() bool {
	return func() bool {
		if Missing(child) {
			return false
		}
		root, err := child.TaskRoot()
		return err == nil && unfinished(root)
	}
}
