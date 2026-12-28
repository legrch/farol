package custody

import (
	"reflect"
	"testing"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Every member of a scope is compared by its owner, so one that is lost on the
// way would refuse or admit another scope.
func TestAScopeReachesItsOwnerWhole(t *testing.T) {
	folder, name := "folder", "Farol"
	for _, held := range []any{
		scope(&computerv1.CustodyScope{TunnelId: "tunnel", ConnectorGeneration: 1, ComputerGeneration: 2, RuntimeGeneration: "runtime",
			ChallengeSha256: "challenge", BuildId: "build", WorkspaceId: &folder, AppName: &name}),
		separateScope(&computerv1.CustodySeparateScope{TunnelId: "tunnel", ConnectorGeneration: 1, ComputerGeneration: 2, RuntimeGeneration: "runtime",
			ChallengeSha256: "challenge", BuildId: "build", WorkspaceId: &folder, AppName: name}),
	} {
		value := reflect.ValueOf(held)
		for i := range value.NumField() {
			if value.Field(i).IsZero() {
				t.Error(value.Type().Name(), value.Type().Field(i).Name)
			}
		}
	}
}
