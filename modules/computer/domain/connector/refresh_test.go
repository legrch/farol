package connector

import (
	"encoding/json"
	"testing"
)

func TestOwnRefreshAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "refresh", func(t *testing.T, input Refresh) any {
		return map[string]any{"own": input.Own()}
	})
}

func TestAnUnreadableRecordIsNeverTheSameGrants(t *testing.T) {
	good := json.RawMessage(`{"generation":1,"workspaces":[{"access":"read","accessCheck":{}}]}`)
	if !sameGrants(good, json.RawMessage(`{"generation":2,"workspaces":[{"access":"read"}]}`)) {
		t.Fatal("a renewed check changed the grants")
	}
	for _, bad := range []string{``, `null`, `[]`, `{"workspaces":null}`, `{"workspaces":[1]}`, `{`} {
		record := json.RawMessage(bad)
		if sameGrants(record, record) {
			t.Errorf("%q matched itself", bad)
		}
	}
	// A number must not be rounded into equality.
	if sameGrants(json.RawMessage(`{"limit":9007199254740993,"workspaces":[]}`),
		json.RawMessage(`{"limit":9007199254740992,"workspaces":[]}`)) {
		t.Fatal("numbers were rounded")
	}
}
