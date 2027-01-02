package refusal

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestARefusalIsComparedByAllItSays(t *testing.T) {
	failure := func(change func(*domain.WorkspaceFailure)) error {
		made := &domain.WorkspaceFailure{
			Code:   "WORKSPACE_UNAVAILABLE",
			Source: "native-workspace",
			Retry:  "never",
		}
		change(made)
		return made
	}
	same := failure(func(*domain.WorkspaceFailure) {})
	want := failure(func(*domain.WorkspaceFailure) {})
	plain := errors.New("plain")
	for name, err := range map[string]error{
		"another value": same,
		"wrapped":       fmt.Errorf("open: %w", same),
		"joined":        errors.Join(plain, same),
	} {
		if !Is(err, want) {
			t.Errorf("%s: %v is not the refusal", name, err)
		}
	}
	for name, err := range map[string]error{
		"none":           nil,
		"another error":  plain,
		"another code":   failure(func(f *domain.WorkspaceFailure) { f.Code = "WORKSPACE_REQUEST_CANCELLED" }),
		"another source": failure(func(f *domain.WorkspaceFailure) { f.Source = "connector" }),
		"another retry":  failure(func(f *domain.WorkspaceFailure) { f.Retry = "later" }),
	} {
		if Is(err, want) {
			t.Errorf("%s: %v passes for the refusal", name, err)
		}
	}
	if !Is(plain, plain) || Is(same, plain) {
		t.Error("an error that is no refusal is compared by identity")
	}
}
