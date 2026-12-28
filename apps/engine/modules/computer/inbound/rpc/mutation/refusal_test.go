package mutation

import (
	"context"
	"errors"
	"fmt"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

// The connector mutation paths share this one mapping.
func TestMutationOutcomeTable(t *testing.T) {
	raw := errors.New("raw")
	for name, tc := range map[string]struct {
		err          error
		status, code string
	}{
		"mutation":         {&mutationct.Failure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant"}, "refused", "AUTHORITY_PATH_DENIED"},
		"mutation-unknown": {&mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}, "unknown", "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"},
		"workspace":        {workspacect.StoreUnavailable(), "refused", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"authority":        {fmt.Errorf("wrapped: %w", authority.Fail("AUTHORITY_EXPIRED", "task-grant")), "refused", "AUTHORITY_EXPIRED"},
	} {
		out, err := classifiedOutcome(tc.err)
		if err != nil || out.Status != tc.status || out.Code != tc.code {
			t.Fatal(name, out, err)
		}
	}
	if out, err := classifiedOutcome(raw); out != nil || err != raw {
		t.Fatal("an unclassified error was mapped")
	}
}

func TestConnectorMutationOutcomeKeepsUnsettledUnknown(t *testing.T) {
	out, err := mutationOutcome(&service.Unsettled{Cause: &mutationct.Failure{Code: "AUTHORITY_PATH_DENIED"}})
	if err != nil || out.Status != "unknown" || out.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		t.Fatal("unsettled attempt became a refusal", out, err)
	}
}

func TestRefusalTellsWhyAWriteWasRefused(t *testing.T) {
	why := func(code string) string { return "workspace_read_only" }
	out, err := refusal(&explained{&mutationct.Failure{Code: "AUTHORITY_PATH_DENIED"}, why})
	if err != nil || out.Status != "refused" || out.Code != "AUTHORITY_PATH_DENIED" || out.RefusalReason != "workspace_read_only" {
		t.Fatal(out, err)
	}
	// Only a refusal is explained, and an unclassified error stays one.
	out, err = refusal(&explained{&mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}, why})
	if err != nil || out.Status != "unknown" || out.RefusalReason != "" {
		t.Fatal(out, err)
	}
	raw := errors.New("raw")
	if out, err = refusal(&explained{raw, why}); out != nil || !errors.Is(err, raw) {
		t.Fatal(out, err)
	}
	if out, err = refusal(errRequest); err != nil || out.Code != "invalid_ingress_request" {
		t.Fatal(out, err)
	}
	if err = ended(&struct{}{}); err != context.Canceled {
		t.Fatal(err)
	}
}
