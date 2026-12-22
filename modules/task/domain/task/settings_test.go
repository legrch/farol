package task

import (
	"encoding/json"
	"testing"
)

func TestTaskSettingsNumberMarshalsAsNumber(t *testing.T) {
	raw, err := json.Marshal([]any{SettingsNumber("18446744073709551615e0"), "18446744073709551615e0"})
	if err != nil || string(raw) != `[18446744073709551615e0,"18446744073709551615e0"]` {
		t.Fatalf("canonical bytes %s, %v", raw, err)
	}
}
