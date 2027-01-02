package session

import (
	"bytes"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
)

func TestReadRefusesWhatTheSchemaRefuses(t *testing.T) {
	operation := &Operation{
		Request:         Request{"o", RetainedAgent, "b"},
		SourceEpoch:     1,
		SummaryDispatch: Observed,
	}
	base := Session{
		binding:   Binding{"a", "a", "a", "a", "a", "a", "a"},
		epoch:     1,
		phase:     Quiescing,
		operation: operation,
	}
	if _, ok := Read(base.Value()); !ok {
		t.Fatal("base")
	}
	// A record from before the completed request was kept has no such key.
	legacy := slices.DeleteFunc(base.Value(), func(m codec.Member) bool { return m.Name == "lastCompletedRequest" })
	if got, ok := Read(legacy); !ok || got.lastCompletedRequest != nil {
		t.Error("a legacy session reads")
	}
	set := func(value codec.Object, name string, to any) codec.Object {
		out := slices.Clone(value)
		for i := range out {
			if out[i].Name == name {
				out[i].Value = to
			}
		}
		return out
	}
	long := codec.Object{{
		Name:  "operationId",
		Value: "o",
	}}
	for name, value := range map[string]any{
		"binding":    set(base.Value(), "binding", codec.Object{}),
		"epoch":      set(base.Value(), "epoch", 0.0),
		"phase":      set(base.Value(), "phase", "resubmit"),
		"operation":  set(base.Value(), "operation", long),
		"checkpoint": set(base.Value(), "lastCheckpointId", ""),
		"completed":  set(base.Value(), "lastCompletedOperationId", ""),
		"blocked":    set(base.Value(), "blockedCode", string(bytes.Repeat([]byte("a"), 161))),
		"request":    set(base.Value(), "lastCompletedRequest", Request{"other", RetainedAgent, "b"}.Value()),
		"shape":      set(base.Value(), "lastCompletedRequest", long),
		"extra": append(base.Value(), codec.Member{
			Name:  "extra",
			Value: nil,
		}),
		"missing": base.Value()[1:],
		"absent":  nil,
	} {
		if _, ok := Read(value); ok {
			t.Errorf("%s accepted", name)
		}
	}
	for _, name := range []string{"sourceEpoch", "summaryDispatch", "checkpointId", "hostContextRef", "source"} {
		raw := members(base.Value())["operation"].(codec.Object)
		if _, ok := Read(set(base.Value(), "operation", set(raw, name, false))); ok {
			t.Errorf("operation %s accepted", name)
		}
	}
}
