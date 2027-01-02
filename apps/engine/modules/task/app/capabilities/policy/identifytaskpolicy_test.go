package policy_test

import (
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

func TestTaskSettingsIdentityMapsEveryPolicyStatus(t *testing.T) {
	service := modelPolicy()
	valid := []byte(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model"}}}}}`)
	digest, err := service.IdentifyTaskPolicy(valid)
	if err != nil {
		t.Fatal(err)
	}
	if digest.Kind != capabilityport.TaskSettingsPolicyValid || digest.SHA256 == "" {
		t.Fatalf("fixture policy is not ready: %#v", digest)
	}
	cases := []struct {
		name    string
		service *policycap.Capability
		raw     []byte
		want    capabilityport.TaskSettingsPolicyIdentity
		wantErr bool
	}{
		{
			name:    "ready",
			service: service,
			raw:     valid,
			want: capabilityport.TaskSettingsPolicyIdentity{
				Kind:   capabilityport.TaskSettingsPolicyValid,
				SHA256: digest.SHA256,
			},
		},
		{
			name:    "missing",
			service: service,
			raw:     nil,
			want:    capabilityport.TaskSettingsPolicyIdentity{Kind: capabilityport.TaskSettingsPolicyMissing},
		},
		{
			name:    "invalid",
			service: service,
			raw:     []byte(`{}`),
			want:    capabilityport.TaskSettingsPolicyIdentity{Kind: capabilityport.TaskSettingsPolicyInvalid},
		},
		{name: "unavailable owner", service: nil, raw: valid, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.service.IdentifyTaskPolicy(c.raw)
			if (err != nil) != c.wantErr || got != c.want {
				t.Fatalf("identity = %#v, %v; want %#v, error %v", got, err, c.want, c.wantErr)
			}
			if c.wantErr && err.Error() != "TASK_CURRENT_SETTINGS_UNAVAILABLE" {
				t.Fatalf("error = %q", err)
			}
		})
	}
}
