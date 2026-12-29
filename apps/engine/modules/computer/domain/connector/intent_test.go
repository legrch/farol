package connector

import "testing"

func TestStartIntent(t *testing.T) {
	for _, test := range []struct {
		intent                                       StartIntent
		repair, reserved, resume, automatic, byFarol bool
	}{
		{StartByOwner, false, false, false, false, false},
		{RepairByOwner, true, false, false, false, false},
		{StartWithKey, false, true, false, false, false},
		{RepairWithKey, true, true, false, false, false},
		{StartAfterChange, false, false, false, false, true},
		{RepairAfterChange, true, false, false, false, true},
		{ResumeAtLaunch, false, false, true, true, true},
		{RepairAtLaunch, true, false, true, true, true},
		{RecoverAfterLoss, false, false, false, true, true},
	} {
		i := test.intent
		if i.Repairs() != test.repair || i.Reserved() != test.reserved || i.Resumes() != test.resume ||
			i.Automatic() != test.automatic || i.ByFarol() != test.byFarol {
			t.Errorf("intent %d: repair=%v reserved=%v resume=%v automatic=%v byFarol=%v",
				i, i.Repairs(), i.Reserved(), i.Resumes(), i.Automatic(), i.ByFarol())
		}
	}
}

func TestOnlyNamedRequestsCanStartWithoutRecoveryEvidence(t *testing.T) {
	for n := 0; n <= 255; n++ {
		i := StartIntent(n)
		switch i {
		case StartByOwner, RepairByOwner, StartWithKey, RepairWithKey, StartAfterChange,
			RepairAfterChange, ResumeAtLaunch, RepairAtLaunch:
			if !i.Requestable() {
				t.Errorf("named request %d refused", i)
			}
		default:
			if i.Requestable() {
				t.Errorf("unexpected request %d", i)
			}
		}
	}
}
