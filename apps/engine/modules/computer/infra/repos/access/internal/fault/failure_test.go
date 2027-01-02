package fault

import (
	"errors"
	"testing"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestCommitFailureKindKeepsAnUnknownOutcomeUnknown(t *testing.T) {
	cause := errors.New("unclassified native cause")
	if got := kernel.Of(&CommitFailure{cause: cause}); got != kernel.Refused {
		t.Fatalf("known commit failure classified %v, want Refused", got)
	}
	if got := kernel.Of(&CommitFailure{
		Unknown: true,
		cause:   cause,
	}); got != kernel.Unknown {
		t.Fatalf("outcome-unknown commit failure classified %v, want Unknown", got)
	}
	if got := kernel.Of(&CommitFailure{}); got != kernel.Refused {
		t.Fatalf("known commit failure without a cause classified %v, want Refused", got)
	}
	if got := (*CommitFailure)(nil).Kind(); got != kernel.Unknown {
		t.Fatalf("nil commit failure classified %v, want Unknown", got)
	}
}
