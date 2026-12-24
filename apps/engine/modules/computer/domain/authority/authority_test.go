package authority

import (
	"errors"
	"fmt"
	"testing"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestExclusionBudgetAndRootScopedApproval(t *testing.T) {
	a, n, _ := fixtures(t)
	a.Workspaces[0].Root = "/"
	n.Workspaces[0].Root = "/"
	n.Workspaces[0].Mode = Exact
	n.Workspaces[0].Paths = []string{"/readme"}
	if _, err := Derive(a, n, now); err != nil {
		t.Fatal(err)
	}
	a, n, _ = fixtures(t)
	for i := 0; i < 20; i++ {
		a.ExcludedPaths = append(a.ExcludedPaths, Exclusion{WorkspaceID: "work", Path: fmt.Sprintf("/work/approval%d", i)})
		n.ExcludedPaths = append(n.ExcludedPaths, Exclusion{WorkspaceID: "work", Path: fmt.Sprintf("/work/task%d", i)})
	}
	_, err := Derive(a, n, now)
	failure(t, err, "AUTHORITY_INFLATION_DENIED", "task-admission")
}

func TestFailureClassifiesItselfAsARefusal(t *testing.T) {
	f := Fail("COMPUTER_REFUSED", "source")
	if f.Kind() != kernel.Refused || f.FailureCode() != "COMPUTER_REFUSED" || f.Retry != "never" {
		t.Fatalf("got kind %v code %q retry %q", f.Kind(), f.FailureCode(), f.Retry)
	}
	if got := kernel.Of(fmt.Errorf("wrapped: %w", f)); got != kernel.Refused {
		t.Fatalf("wrapped failure classified %v, want Refused", got)
	}
	var _ kernel.Classified = f
}

func TestNilFailureIsUnknownWithoutCode(t *testing.T) {
	var f *Failure
	if f.Kind() != kernel.Unknown || f.FailureCode() != "" {
		t.Fatalf("nil failure answered kind %v code %q", f.Kind(), f.FailureCode())
	}
	if got := kernel.Of(error(f)); got != kernel.Unknown {
		t.Fatalf("nil failure classified %v, want Unknown", got)
	}
}

func TestUnknownEffectCodesNeverClassifyAsRefusals(t *testing.T) {
	refused := Fail("WORKSPACE_PATH_REFUSED", "native-workspace")
	for _, code := range []string{"WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED", "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN"} {
		for _, source := range []string{"native-workspace", "operation-store", "connector-owner"} {
			unknown := Fail(code, source)
			if unknown.Kind() != kernel.Unknown || unknown.FailureCode() != code {
				t.Fatalf("%s from %s: kind %v code %q", code, source, unknown.Kind(), unknown.FailureCode())
			}
			for name, err := range map[string]error{
				"direct":           unknown,
				"wrapped":          fmt.Errorf("x: %w", unknown),
				"joined after":     errors.Join(refused, unknown),
				"joined before":    errors.Join(unknown, refused),
				"wrapped in a set": fmt.Errorf("y: %w", errors.Join(refused, fmt.Errorf("x: %w", unknown))),
			} {
				if got := kernel.Of(err); got != kernel.Unknown {
					t.Fatalf("%s from %s, %s: classified %v, want Unknown", code, source, name, got)
				}
			}
		}
	}
	for _, code := range []string{"WORKSPACE_PATH_REFUSED", "WORKSPACE_HELPER_FAILED", "WORKSPACE_MUTATION_CANCELLED", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"} {
		if got := Fail(code, "native-workspace").Kind(); got != kernel.Refused {
			t.Fatalf("%s classified %v, want Refused", code, got)
		}
	}
}
