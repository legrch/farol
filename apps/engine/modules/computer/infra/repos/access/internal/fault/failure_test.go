package fault

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestCommitFailureKindKeepsAnUnknownOutcomeUnknown(t *testing.T) {
	cause := errors.New("unclassified native cause")
	if got := failure.Of(&CommitFailure{cause: cause}); got != failure.Refused {
		t.Fatalf("known commit failure classified %v, want Refused", got)
	}
	if got := failure.Of(&CommitFailure{
		Unknown: true,
		cause:   cause,
	}); got != failure.Unknown {
		t.Fatalf("outcome-unknown commit failure classified %v, want Unknown", got)
	}
	if got := failure.Of(&CommitFailure{}); got != failure.Refused {
		t.Fatalf("known commit failure without a cause classified %v, want Refused", got)
	}
	if got := (*CommitFailure)(nil).Kind(); got != failure.Unknown {
		t.Fatalf("nil commit failure classified %v, want Unknown", got)
	}
}
