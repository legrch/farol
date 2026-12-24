package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// bindingsMatch reports whether every owner mutation binding of the raw frame
// is exactly the representation its decoded value marshals to. A native
// intent materializes every Go Binding field, so a representation the host
// cannot compare exactly is refused before any pending intent or archive
// effect. The four existing optional Identity zeros remain compatible with
// its codec. This is wire correlation only; the retained canonical
// inspections still own binding validity, custody and effect eligibility.
func bindingsMatch(ctx context.Context, raw []byte, selected store.PreservedRecoveryInput) bool {
	if ctx == nil || ctx.Err() != nil || len(selected.Mutations) > recovery.PreservedMutations {
		return false
	}
	var frame struct {
		Mutations []struct{ Binding json.RawMessage }
	}
	if json.Unmarshal(raw, &frame) != nil || len(frame.Mutations) != len(selected.Mutations) {
		return false
	}
	decode := func(raw []byte) (map[string]any, bool) {
		var value map[string]any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if decoder.Decode(&value) != nil || value == nil || decoder.Decode(new(any)) != io.EOF {
			return nil, false
		}
		return value, true
	}
	for i, mutation := range selected.Mutations {
		if ctx.Err() != nil {
			return false
		}
		expected, err := json.Marshal(mutation.Binding)
		if err != nil {
			return false
		}
		want, wantOK := decode(expected)
		got, gotOK := decode(frame.Mutations[i].Binding)
		if !wantOK || !gotOK {
			return false
		}
		wantIdentity, wantOK := want["Identity"].(map[string]any)
		gotIdentity, gotOK := got["Identity"].(map[string]any)
		if !wantOK || !gotOK {
			return false
		}
		for _, field := range []string{"SessionID", "TaskID", "TaskEpoch", "ParticipantID"} {
			if _, exists := gotIdentity[field]; !exists {
				gotIdentity[field] = wantIdentity[field]
			}
		}
		if !reflect.DeepEqual(got, want) {
			return false
		}
	}
	return ctx.Err() == nil
}
