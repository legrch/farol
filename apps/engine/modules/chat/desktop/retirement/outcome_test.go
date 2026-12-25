package retirement

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func sameObject(t *testing.T, got []byte, want string) bool {
	t.Helper()
	var left, right map[string]any
	if json.Unmarshal(got, &left) != nil || json.Unmarshal([]byte(want), &right) != nil {
		return false
	}
	return reflect.DeepEqual(left, right)
}

// storeCode is a classified code of another owner, as a repository's is.
type storeCode string

func (c storeCode) Error() string { return string(c) }

// Only the handoff owner's own UNKNOWN and every unclassified failure stay
// unknown; its other codes are refusals. A success that fails its own wire
// shape is no success.
func TestOutcomeClassification(t *testing.T) {
	for name, c := range map[string]struct {
		err          error
		status, code string
	}{
		"refused":      {app.Refused, "refused", "CHAT_HANDOFF_REFUSED"},
		"invalid":      {app.Invalid, "refused", "CHAT_HANDOFF_INVALID"},
		"nonempty":     {app.Nonempty, "refused", "CHAT_HANDOFF_NONEMPTY"},
		"cancelled":    {app.Cancelled, "refused", "CHAT_HANDOFF_CANCELLED"},
		"wrapped":      {fmt.Errorf("publish: %w", app.Refused), "refused", "CHAT_HANDOFF_REFUSED"},
		"unknown":      {app.Unknown, "unknown", "CHAT_HANDOFF_UNKNOWN"},
		"wrapped-unkn": {errors.Join(app.Unknown, errors.New("lost")), "unknown", "CHAT_HANDOFF_UNKNOWN"},
		"foreign-code": {storeCode("CHAT_HANDOFF_STORE_REFUSED"), "unknown", "NATIVE_RETIREMENT_UNKNOWN"},
		"unclassified": {errors.New("lost"), "unknown", "NATIVE_RETIREMENT_UNKNOWN"},
		"cancel":       {context.Canceled, "unknown", "NATIVE_RETIREMENT_UNKNOWN"},
	} {
		out, err := outcome("CoreRetirementPrepared", nil, c.err)
		if err != nil || out == nil || out.Status != c.status || out.Code != c.code || out.Data != nil {
			t.Errorf("%s: %+v %v", name, out, err)
		}
	}
	digest := strings.Repeat("a", 64)
	out, err := outcome("CoreRetirementPrepared", wire.CoreRetirementPrepared{HandoffId: "handoff-1", ReceiptDigest: digest}, nil)
	if err != nil || out.Status != "ok" || out.Code != "" || string(out.Data) != `{"handoffId":"handoff-1","receiptDigest":"`+digest+`"}` {
		t.Fatal("exact success", out, err)
	}
	if out, err = outcome("CoreRetirementPrepared", wire.CoreRetirementPrepared{HandoffId: "handoff-1"}, nil); out != nil || !errors.Is(err, app.Unknown) {
		t.Fatal("malformed success was answered", out, err)
	}
}
