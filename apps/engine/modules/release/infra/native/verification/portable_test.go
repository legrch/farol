//go:build unix && !(linux && farol_linux_desk)

package verification

import "testing"

func TestAProductRunsTheReviewedExtractor(t *testing.T) {
	if New(nil, nil).digest != extractorDigest {
		t.Fatal("another extractor is admitted")
	}
}
