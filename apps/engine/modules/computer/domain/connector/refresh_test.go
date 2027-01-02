package connector

import (
	"encoding/json"
	"testing"
)

func TestOwnRefreshAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "refresh", func(t *testing.T, input refreshRow) any {
		return map[string]any{"own": input.refresh().Own()}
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
	// Nothing may follow the record, and no key may repeat: a map would keep
	// only the last one and hide the other.
	for _, bad := range []string{
		`{"workspaces":[]} {}`, `{"workspaces":[]} x`, `{"workspaces":[]}]`,
		`{"workspaces":[],"workspaces":[]}`, `{"a":1,"\u0061":2,"workspaces":[]}`,
		`{"workspaces":[{"access":"write","access":"read"}]}`,
		`{"workspaces":[{"accessCheck":{"a":1,"a":2}}]}`,
	} {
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
