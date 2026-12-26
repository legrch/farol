package settled

import "testing"

func TestOnlyARefusedApplyOfThisTargetHoldsRestart(t *testing.T) {
	for _, code := range []string{NotStarted, "helper_spawn_failed", "helper_preflight_failed", "helper_go_core_required", "owner_home_invalid", "promotion_lease_unconfirmed", "spawn_record_required", "helper_lifetime_unavailable", "quit_deadline_expired", "quit_effect_not_allowed"} {
		if !HoldsRestart(target, op, "apply", code) {
			t.Error(code)
		}
		for _, field := range []string{"digest", "build", "version", "action"} {
			different := op
			action := "apply"
			switch field {
			case "digest":
				different.Target.Digest += "2"
			case "build":
				different.Target.BuildID += "2"
			case "version":
				different.Target.Version += "2"
			case "action":
				action = "rollback"
			}
			if HoldsRestart(target, different, action, code) {
				t.Errorf("held %s after changing %s", code, field)
			}
		}
	}
	for _, code := range []string{"", "process_identity", "spawn_record_failed", "helper_lifetime_unknown", "helper_spawn_failed_extra"} {
		if HoldsRestart(target, op, "apply", code) {
			t.Errorf("misclassified %s", code)
		}
	}
}
