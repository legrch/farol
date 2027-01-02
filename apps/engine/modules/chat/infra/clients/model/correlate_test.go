package model_test

import (
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	modelclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/model"
)

func TestBrowserPortKeepsTheCaptureAndItsOriginalDeadline(t *testing.T) {
	f := existingOwners(t)
	var models clientport.BrowserModels = modelclient.Client{}
	assistant, err := models.Correlate(clientport.CorrelateParams{
		Capture:     f.capture,
		Approval:    f.source.Approval,
		Observation: f.source.Observation,
		NowMillis:   100,
	})
	if err != nil || assistant.Resolved() != prepare(t, f).Resolved() {
		t.Fatal(assistant, err)
	}
	if err := assistant.Recheck(101); err != nil {
		t.Fatal(err)
	}
	if err := assistant.Recheck(f.source.Observation.ExpiresAtMillis); err != domain.ErrApprovalStale {
		t.Fatal("recheck renewed the observation", err)
	}
	refused, err := models.Correlate(clientport.CorrelateParams{
		Capture:     selection.Capture{},
		Approval:    f.source.Approval,
		Observation: f.source.Observation,
		NowMillis:   100,
	})
	if refused != nil || err != modelclient.Invalid {
		t.Fatal("refused correlation returned a model", refused, err)
	}
}
