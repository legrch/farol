package selection

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

func TestSearchNeedsAKnownChannel(t *testing.T) {
	search := Newer(Installed{Version: "0.5.9", BuildVersion: "9"}, "beta", signature.Pin{})
	if result, over := search.Result(); !over || result.Refusal != InstalledInvalid {
		t.Fatalf("%+v %t", result, over)
	}
}

func TestSearchKeepsItsResult(t *testing.T) {
	search := Newer(Installed{Version: "0.5.9", BuildVersion: "9"}, Stable, signature.Pin{})
	read, _ := search.Next()
	search.Take(Answer{Body: []byte("[]"), FinalURL: read.URL})
	search.Take(Answer{Refusal: Oversize})
	if result, over := search.Result(); !over || result != (Result{}) {
		t.Fatalf("%+v %t", result, over)
	}
}

func TestSearchTakesNoOtherRefusalFromARequest(t *testing.T) {
	for given, want := range map[Refusal]Refusal{RateLimited: RateLimited, PackageMismatch: PackageMismatch, FormatNewer: NetworkFailure, "lost": NetworkFailure} {
		search := Own(Installed{Version: "0.5.9", BuildVersion: "9"}, Stable, signature.Pin{})
		search.Take(Answer{Refusal: given, Reason: "word", RetryAt: 7})
		if result, _ := search.Result(); result.Refusal != want || result.Reason != "word" || result.RetryAt != 7 {
			t.Fatalf("%q: %+v", given, result)
		}
	}
}
