//go:build linux && farol_linux_desk

package verification

import "testing"

func TestTheDeskExtractorIsNamedByItsBuild(t *testing.T) {
	if extractorPin() != extractorDigest {
		t.Fatal("a build that names none has another one")
	}
	deskExtractor = "named"
	defer func() { deskExtractor = "" }()
	if extractorPin() != "named" {
		t.Fatal("the named extractor is not the one")
	}
}
