package domain

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestIntentRefusalReportsItsTextThroughAWrap(t *testing.T) {
	refusal := IntentRefusal("busy")
	var found IntentRefusal
	if refusal.Error() != "busy" || !errors.As(fmt.Errorf("promote: %w", refusal), &found) || found != refusal || !errors.Is(found, refusal) {
		t.Fatal(refusal.Error(), found)
	}
}

func TestFailureClassifiesItselfAsARefusal(t *testing.T) {
	f := &AuthorityFailure{
		Code:   "COMPUTER_REFUSED",
		Source: "source",
		Retry:  "never",
	}
	if f.Kind() != failure.Refused || f.FailureCode() != "COMPUTER_REFUSED" || f.Retry != "never" {
		t.Fatalf("got kind %v code %q retry %q", f.Kind(), f.FailureCode(), f.Retry)
	}
	if got := failure.Of(fmt.Errorf("wrapped: %w", f)); got != failure.Refused {
		t.Fatalf("wrapped failure classified %v, want Refused", got)
	}
	var _ failure.Classified = f
}

func TestNilFailureIsUnknownWithoutCode(t *testing.T) {
	var f *AuthorityFailure
	if f.Kind() != failure.Unknown || f.FailureCode() != "" {
		t.Fatalf("nil failure answered kind %v code %q", f.Kind(), f.FailureCode())
	}
	if got := failure.Of(error(f)); got != failure.Unknown {
		t.Fatalf("nil failure classified %v, want Unknown", got)
	}
}

func TestUnknownEffectCodesNeverClassifyAsRefusals(t *testing.T) {
	refused := &AuthorityFailure{
		Code:   "WORKSPACE_PATH_REFUSED",
		Source: "native-workspace",
	}
	for _, code := range []string{"WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN"} {
		for _, source := range []string{"native-workspace", "operation-store", "connector-owner"} {
			unknown := &AuthorityFailure{
				Code:   code,
				Source: source,
			}
			if unknown.Kind() != failure.Unknown || unknown.FailureCode() != code {
				t.Fatalf("%s from %s: kind %v code %q", code, source, unknown.Kind(), unknown.FailureCode())
			}
			for name, err := range map[string]error{
				"direct":           unknown,
				"wrapped":          fmt.Errorf("x: %w", unknown),
				"joined after":     errors.Join(refused, unknown),
				"joined before":    errors.Join(unknown, refused),
				"wrapped in a set": fmt.Errorf("y: %w", errors.Join(refused, fmt.Errorf("x: %w", unknown))),
			} {
				if got := failure.Of(err); got != failure.Unknown {
					t.Fatalf("%s from %s, %s: classified %v, want Unknown", code, source, name, got)
				}
			}
		}
	}
	for _, code := range []string{"WORKSPACE_PATH_REFUSED", "WORKSPACE_HELPER_FAILED", "WORKSPACE_MUTATION_CANCELLED", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"} {
		if got := (&AuthorityFailure{
			Code:   code,
			Source: "native-workspace",
		}).Kind(); got != failure.Refused {
			t.Fatalf("%s classified %v, want Refused", code, got)
		}
	}
}

// Both types keep the cause's text and identity.
func TestRefusalAndUncertainKeepTheirCause(t *testing.T) {
	cause := errors.New("cause")
	for _, err := range []error{&PublicationRefusal{Cause: cause}, &PublicationUncertain{Cause: cause}} {
		if err.Error() != "cause" || !errors.Is(err, cause) {
			t.Fatal(err)
		}
	}
}
