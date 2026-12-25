//go:build linux && farol_linux_desk

package verification

// deskExtractor is set by the linker: the machine unpacks with the script that
// the macOS extractor replaced.
var deskExtractor string

func extractorPin() string {
	if deskExtractor == "" {
		return extractorDigest
	}
	return deskExtractor
}
