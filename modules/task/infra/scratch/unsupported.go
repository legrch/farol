//go:build !darwin

package scratch

// No lexical, HOME/cwd, or weaker-platform fallback.
func nativeSystem() System { return nil }
