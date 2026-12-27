//go:build unix && !(linux && farol_linux_desk)

package verification

// extractorPin is the only extractor a product runs.
func extractorPin() string { return extractorDigest }

// enginePlatform is what the engine of a product was built for.
func enginePlatform() (goos, goarch string) { return "darwin", "arm64" }
