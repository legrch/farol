package custody

import (
	"context"
	"errors"
	"reflect"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func full() wire.SettingsDocumentState {
	document, fault, held, withheld := "e30=", "SETTINGS_UNAVAILABLE", "SETTINGS_SAVED_ACCESS_HELD", false
	return wire.SettingsDocumentState{Sequence: "18446744073709551615", Document: &document, Error: &fault, Held: &held,
		Withheld: &withheld, Served: "granted",
		Publication: &wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "2", SettingsRevision: "3", Generation: "4",
			ApprovalDigest: "digest", PublishOperationId: "operation"},
		Unproven: &wire.SettingsDocumentUnproven{ExecutablePath: "/codex", ExecutableSha256: "sha"}}
}

// A member that the full state leaves out would go unproven below.
func TestTheFullStateHasEveryMember(t *testing.T) {
	state := full()
	for _, part := range []any{state, *state.Publication, *state.Unproven} {
		value := reflect.ValueOf(part)
		for i := range value.NumField() {
			if value.Field(i).IsZero() {
				t.Error(value.Type().Name(), value.Type().Field(i).Name)
			}
		}
	}
}

func TestAStateSurvivesBothWaysUnchanged(t *testing.T) {
	for name, state := range map[string]wire.SettingsDocumentState{"full": full(), "minimal": {Sequence: "0", Served: "none"}} {
		if got := shownState(message(state)); !reflect.DeepEqual(got, state) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestAReadIsGivenAsItCame(t *testing.T) {
	got, err := reading(func(context.Context) (wire.SettingsDocumentState, error) { return full(), nil })(t.Context())
	if err != nil || !reflect.DeepEqual(shownState(got), full()) {
		t.Fatal(got, err)
	}
	lost := errors.New("lost")
	got, err = reading(func(context.Context) (wire.SettingsDocumentState, error) { return full(), lost })(t.Context())
	if got != nil || !errors.Is(err, lost) {
		t.Fatal(got, err)
	}
}
