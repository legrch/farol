//go:build unix && !(linux && farol_linux_desk)

package verification

// extractorPin is the only extractor a product runs.
func extractorPin() string { return extractorDigest }
