package boot

import (
	"testing"

	taskport "github.com/legrch/farol/modules/task/app/port"
	modelapp "github.com/legrch/farol/modules/task/app/services/modelpolicy"
	modelnative "github.com/legrch/farol/modules/task/infra/modelpolicy"
)

// The settings adapter test carries its own copy of this mapper because it
// cannot import boot; this pins the original so the copy cannot drift.
func TestTaskSettingsIdentityMapsEveryPolicyStatus(t *testing.T) {
	policy := modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
	valid := []byte(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model"}}}}}`)
	digest := policy.Identity(valid)
	if digest.Status != modelapp.Ready || digest.ConfigSHA256 == "" {
		t.Fatalf("fixture policy is not ready: %#v", digest)
	}
	cases := []struct {
		name    string
		policy  *modelapp.Service
		raw     []byte
		want    taskport.TaskSettingsPolicyIdentity
		wantErr bool
	}{
		{name: "ready", policy: policy, raw: valid, want: taskport.TaskSettingsPolicyIdentity{Kind: taskport.TaskSettingsPolicyValid, SHA256: digest.ConfigSHA256}},
		{name: "missing", policy: policy, raw: nil, want: taskport.TaskSettingsPolicyIdentity{Kind: taskport.TaskSettingsPolicyMissing}},
		{name: "invalid", policy: policy, raw: []byte(`{}`), want: taskport.TaskSettingsPolicyIdentity{Kind: taskport.TaskSettingsPolicyInvalid}},
		{name: "unavailable owner", policy: nil, raw: valid, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := taskSettingsIdentity{c.policy}.IdentifyTaskPolicy(c.raw)
			if (err != nil) != c.wantErr || got != c.want {
				t.Fatalf("identity = %#v, %v; want %#v, error %v", got, err, c.want, c.wantErr)
			}
			if c.wantErr && err.Error() != "TASK_CURRENT_SETTINGS_UNAVAILABLE" {
				t.Fatalf("error = %q", err)
			}
		})
	}
}
