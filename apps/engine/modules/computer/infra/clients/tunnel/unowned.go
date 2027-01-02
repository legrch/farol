//go:build unix

package tunnel

// Unowned is the Stop of a backend that has built no supervisor yet: it asks the
// lock under root as every Stop does.
func (Factory) Unowned(root string) error {
	return supervisor(Config{Root: root}).Stop()
}
