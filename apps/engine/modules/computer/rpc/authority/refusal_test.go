package authority

import (
	"context"
	"errors"
	"fmt"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/pkg/envelope"
)

func TestNoFailureIsClassifiedHere(t *testing.T) {
	lost := errors.New("lost")
	if outcome, err := refusal(lost); outcome != nil || !errors.Is(err, lost) {
		t.Fatal(outcome, err)
	}
	if err := ended(new(struct{})); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// An authority failure whose code says the effect is unknown or unconfirmed is
// never reported as a refusal by the shared mapper, in any wrapping.
func TestUnknownEffectAuthorityFailuresStayUnknown(t *testing.T) {
	refused := domain.Fail("WORKSPACE_PATH_REFUSED", "native-workspace")
	for _, unknown := range []*domain.Failure{
		domain.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace"),
		domain.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store"),
		domain.Fail("COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED", "connector-owner"),
	} {
		for name, err := range map[string]error{
			"direct":        unknown,
			"wrapped":       fmt.Errorf("x: %w", unknown),
			"joined after":  errors.Join(refused, unknown),
			"joined before": errors.Join(unknown, refused),
		} {
			out, got := envelope.Result(nil, err)
			if out != nil || got != err {
				t.Fatalf("%s from %s, %s: mapped to %+v, %v", unknown.Code, unknown.Source, name, out, got)
			}
		}
	}
	out, err := envelope.Result(nil, fmt.Errorf("x: %w", refused))
	if err != nil || out == nil || out.Status != "refused" || out.Code != "WORKSPACE_PATH_REFUSED" {
		t.Fatalf("ordinary refusal mapped to %+v, %v", out, err)
	}
}
