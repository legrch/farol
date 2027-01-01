package publication

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestClassifiedKeepsOnlyActionableGrantRefusals(t *testing.T) {
	if classified(nil) != nil {
		t.Fatal("success became a refusal")
	}
	for _, reason := range []error{domain.ErrFullAccess, domain.ErrAgentWorkspace, domain.ErrIdentity} {
		if got := classified(fmt.Errorf("grant: %w", reason)); got != reason {
			t.Errorf("classified %v as %v", reason, got)
		}
	}
	if got := classified(errors.New("read failed")); got != domain.ErrUnavailable {
		t.Fatal(got)
	}
}
