package retirement

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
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
func TestRefusalClassification(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		status string
		code   string
	}{
		"refused":      {domain.ErrHandoffRefused, "refused", "CHAT_HANDOFF_REFUSED"},
		"invalid":      {domain.ErrHandoffInvalid, "refused", "CHAT_HANDOFF_INVALID"},
		"nonempty":     {domain.ErrHandoffNonempty, "refused", "CHAT_HANDOFF_NONEMPTY"},
		"cancelled":    {domain.ErrHandoffCancelled, "refused", "CHAT_HANDOFF_CANCELLED"},
		"wrapped":      {fmt.Errorf("publish: %w", domain.ErrHandoffRefused), "refused", "CHAT_HANDOFF_REFUSED"},
		"unknown":      {domain.ErrHandoffUnknown, "unknown", "CHAT_HANDOFF_UNKNOWN"},
		"wrapped-unkn": {errors.Join(domain.ErrHandoffUnknown, errors.New("lost")), "unknown", "CHAT_HANDOFF_UNKNOWN"},
		"foreign-code": {storeCode("CHAT_HANDOFF_STORE_REFUSED"), "unknown", "NATIVE_RETIREMENT_UNKNOWN"},
		"unclassified": {errors.New("lost"), "unknown", "NATIVE_RETIREMENT_UNKNOWN"},
		"cancel":       {context.Canceled, "unknown", "NATIVE_RETIREMENT_UNKNOWN"},
		"answer":       {invocation.ErrAnswer, "unknown", "NATIVE_RETIREMENT_UNKNOWN"},
	} {
		out, err := refusal(c.err)
		if err != nil || out == nil || out.Status != c.status || out.Code != c.code || out.Data != nil {
			t.Errorf("%s: %+v %v", name, out, err)
		}
	}
	o := &owner{}
	out := call(t, o, "core.retirement.prepare", envelope.Request{
		OperationID: "operation",
		Body:        []byte(`{"handoffId":"handoff-1"}`),
	})
	if out.Status != "ok" || out.Code != "" || string(out.Data) != `{"handoffId":"handoff-1","receiptDigest":"`+exactDigest+`"}` {
		t.Fatal("exact success", out)
	}
	o.published = "other handoff"
	out = call(t, o, "core.retirement.prepare", envelope.Request{
		OperationID: "operation",
		Body:        []byte(`{"handoffId":"handoff-1"}`),
	})
	if out.Status != "unknown" || out.Code != "NATIVE_RETIREMENT_UNKNOWN" || out.Data != nil {
		t.Fatal("malformed success was answered", out)
	}
}
