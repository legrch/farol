//go:build !darwin && !linux

package scratch

// No lexical, HOME/cwd, or weaker-platform fallback.
func nativeSystem() System { return nil }
