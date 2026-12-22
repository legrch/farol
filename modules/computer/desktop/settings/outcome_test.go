package settings

import (
	"context"
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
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
