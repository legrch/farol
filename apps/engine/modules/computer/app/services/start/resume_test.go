package start

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestTheResumeIsAnsweredByTheStartOwner(t *testing.T) {
	ctx := context.Background()
	w, s := newWorld(t, "stopped")
	resumes := Resumes{Owner: s}
	if state := resumes.State(); state != (capability.ResumeState{}) {
		t.Fatalf("%+v", state)
	}
	w.claimed = true
	if answer := resumes.Start(ctx, false, false); answer.Status != connector.RecordRefused || answer.Code != "CONNECTOR_ALREADY_RUNNING" {
		t.Fatal(answer)
	}
	w.claimed = false
	// Without the holds of the resume nothing is stopped.
	if answer := resumes.Stop(ctx); answer.Status != connector.RecordRefused || answer.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal(answer)
	}
}

func TestResumeStartIntents(t *testing.T) {
	for _, test := range []struct {
		repair, resume bool
		want           connector.StartIntent
	}{
		{false, false, connector.StartByOwner},
		{true, false, connector.RepairByOwner},
		{false, true, connector.ResumeAtLaunch},
		{true, true, connector.RepairAtLaunch},
	} {
		if got := resumeIntent(test.repair, test.resume); got != test.want {
			t.Errorf("%+v: intent %d", test, got)
		}
	}
}
