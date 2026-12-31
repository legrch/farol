package authority

import (
	"errors"
	"reflect"
	"testing"
)

func TestRouteRefusalNamesWhatAnOperationMayHear(t *testing.T) {
	cause := errors.New("unclassified")
	if RouteRefusal(cause) != cause || RouteRefusal(nil) != nil {
		t.Fatal("unclassified failure was reclassified")
	}
	for _, tc := range []struct{ code, source, wantSource string }{
		{"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "approval-refresh", "authority-store"},
		{"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "connector-owner", "authority-store"},
		{"AUTHORITY_EXPIRED", "connector-owner", "connector-owner"},
		{"AUTHORITY_EXPIRED", "task-grant", "task-grant"},
	} {
		if err := RouteRefusal(Fail(tc.code, tc.source)); !reflect.DeepEqual(err, error(Fail(tc.code, tc.wantSource))) {
			t.Fatal(tc, err)
		}
	}
}

func TestRequiredCapabilityRefusesBeforeTheLease(t *testing.T) {
	const observation Capability = "observation"
	held := Grant{Policy: Policy{Capabilities: []Capability{Read, Shell, NetworkUse}, Commands: FullCommands}}
	narrow := Grant{Policy: Policy{Capabilities: []Capability{Read, Shell}, Commands: WorkspaceCommands}}
	full, verification := Approval{Commands: FullCommands}, Approval{Commands: VerificationCommands}
	for name, tc := range map[string]struct {
		kind     Capability
		grant    Grant
		approval Approval
		empty    bool
		want     Capability
		code     string
	}{
		"granted":                        {Read, held, full, false, Read, ""},
		"not granted":                    {Write, held, full, false, "", "AUTHORITY_CAPABILITY_DENIED"},
		"network is never admitted":      {NetworkUse, held, full, false, "", "AUTHORITY_CAPABILITY_DENIED"},
		"empty catalogue":                {List, Grant{}, Approval{}, true, List, ""},
		"observation needs Shell":        {observation, held, full, false, Shell, ""},
		"observation without the grant":  {observation, narrow, full, false, "", "AUTHORITY_COMMAND_DENIED"},
		"observation without the owner":  {observation, held, verification, false, "", "AUTHORITY_COMMAND_DENIED"},
		"observation without Shell":      {observation, Grant{Policy: Policy{Commands: FullCommands}}, full, false, "", "AUTHORITY_CAPABILITY_DENIED"},
		"observation of empty catalogue": {observation, Grant{}, full, true, "", "AUTHORITY_COMMAND_DENIED"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := RequiredCapability(tc.kind, observation, tc.grant, tc.approval, tc.empty)
			var failure *Failure
			if tc.code == "" && err != nil || tc.code != "" && (!errors.As(err, &failure) || failure.Code != tc.code || failure.Source != "task-grant") || got != tc.want {
				t.Fatal(got, err)
			}
		})
	}
}
