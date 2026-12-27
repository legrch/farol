//go:build !(linux && farol_linux_desk)

// Package trace marks the installed updater's durable steps. The update suite
// builds with the farol_linux_desk tag on Linux to run the Go half over a
// disposable tree; in every other build, every macOS one included, this is a
// false constant and functions that do nothing. The product's build refuses a
// binary that was built with any tag.
package trace

// On is true only in a desk build.
const On = false

// Step marks a durable step. A desk build may end the process there.
func Step(string) {}

// Home is the owner's home folder on a desk build's machine.
func Home() string { return "" }

// Opened records what a desk build would have asked /usr/bin/open for.
func Opened([]string) error { return nil }
