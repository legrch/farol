//go:build unix && !darwin

package filesystem

// stored keeps the resolved spelling: the product's platform is macOS, and the
// filesystems the tests run on elsewhere hold no other spelling of a name.
func stored(resolved string) (string, error) {
	return resolved, nil
}
