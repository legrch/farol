package policy_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	modelnative "github.com/legrch/farol/apps/engine/modules/task/infra/policy"
)

func TestTaskSettingsIdentityMapsEveryPolicyStatus(t *testing.T) {
	service := modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
	valid := []byte(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model"}}}}}`)
	digest, err := service.Identity(context.Background(), modelapp.IdentityQuery{Config: valid})
	if err != nil {
		t.Fatal(err)
	}
	if digest.Status != modelapp.Ready || digest.ConfigSHA256 == "" {
		t.Fatalf("fixture policy is not ready: %#v", digest)
	}
	cases := []struct {
		name    string
		service *modelapp.Service
		raw     []byte
		want    capability.TaskSettingsPolicyIdentity
		wantErr bool
	}{
		{name: "ready", service: service, raw: valid, want: capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyValid, SHA256: digest.ConfigSHA256}},
		{name: "missing", service: service, raw: nil, want: capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyMissing}},
		{name: "invalid", service: service, raw: []byte(`{}`), want: capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyInvalid}},
		{name: "unavailable owner", service: nil, raw: valid, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := modelapp.Identities{Policy: c.service}.IdentifyTaskPolicy(c.raw)
			if (err != nil) != c.wantErr || got != c.want {
				t.Fatalf("identity = %#v, %v; want %#v, error %v", got, err, c.want, c.wantErr)
			}
			if c.wantErr && err.Error() != "TASK_CURRENT_SETTINGS_UNAVAILABLE" {
				t.Fatalf("error = %q", err)
			}
		})
	}
}
