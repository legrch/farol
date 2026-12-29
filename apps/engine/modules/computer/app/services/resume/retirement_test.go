package resume

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestStopWaitsForNothingElse(t *testing.T) {
	w := compose(t, older(ready()))
	w.verify = func(_ context.Context, check capability.ResumeVerification) capability.ResumeAnswer {
		w.stopTaken()
		w.stopAnswered()
		return w.passes(check)
	}
	if got := w.launch(); got != VerificationRefused {
		t.Fatal(got)
	}
	w.expect("verify:other")
}
