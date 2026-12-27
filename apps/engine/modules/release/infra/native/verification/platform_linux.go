//go:build linux && farol_linux_desk

package verification

import "runtime"

// deskExtractor is set by the linker: the machine unpacks with the script that
// the macOS extractor replaced.
var deskExtractor string

func extractorPin() string {
	if deskExtractor == "" {
		return extractorDigest
	}
	return deskExtractor
}

// enginePlatform is what the engine of a desk build was built for: this machine.
func enginePlatform() (goos, goarch string) { return runtime.GOOS, runtime.GOARCH }
