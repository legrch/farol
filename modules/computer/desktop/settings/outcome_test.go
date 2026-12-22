package settings

import (
	"context"
	"errors"
	"fmt"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
)

func TestSettingsDeliveryStatusesAndCodes(t *testing.T) {
	for err, want := range map[error]string{
		delivery.ErrInvalid:         "refused settings_delivery_invalid",
		delivery.ErrConflict:        "refused settings_delivery_conflict",
		delivery.ErrConsumed:        "refused settings_delivery_attempt_consumed",
		delivery.ErrNotWritten:      "refused settings_delivery_not_written",
		delivery.ErrCapacity:        "refused settings_delivery_retention_full",
		delivery.ErrFenced:          "unknown settings_delivery_publication_unknown",
		delivery.ErrNotReady:        "unknown settings_delivery_result_not_ready",
		delivery.ErrEffectUnsettled: "unknown settings_delivery_effect_unsettled",
		context.DeadlineExceeded:    "unknown settings_delivery_unavailable",
	} {
		for _, value := range []error{err, errors.Join(errors.New("cause"), err)} {
			out, failed := deliveryOutcome("SettingsDeliveryResult", nil, value)
			if failed != nil || out.Status+" "+out.Code != want || out.Data != nil {
				t.Fatalf("%v: %+v %v", value, out, failed)
			}
		}
	}
	out, err := deliveryOutcome("SettingsDeliveryResult", &wire.SettingsDeliveryResult{State: "other"}, nil)
	if err != nil || out.Status != "unknown" || out.Code != "settings_delivery_result_invalid" || out.Data != nil {
		t.Fatalf("invalid result %+v %v", out, err)
	}
}

func TestSettingsMutationOutcomeTable(t *testing.T) {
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
		out, err := mutationOutcome(nil, tc.err)
		if err != nil || out.Status != tc.status || out.Code != tc.code {
			t.Fatal(name, out, err)
		}
	}
	if out, err := mutationOutcome(nil, raw); out != nil || err != raw {
		t.Fatal("an unclassified error was mapped")
	}
	if out, err := mutationOutcome(map[string]string{"a": "b"}, nil); err != nil || out.Status != "ok" {
		t.Fatal("result", out, err)
	}
}
