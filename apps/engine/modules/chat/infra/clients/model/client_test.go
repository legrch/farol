package model_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	approvalcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	selectioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/model"
)

type clock struct{ now uint64 }

func (c *clock) NowMillis() uint64 { return c.now }

type fixture struct {
	capture selection.Capture
	source  model.BrowserSource
	owner   *approvalcap.Capability
	grant   client.AccountGrant
	clock   *clock
}

func existingOwners(t *testing.T) fixture {
	t.Helper()
	// Same declaration shape as the existing controlled startup profile, passed
	// through the actual Browser app resolver. No native/provider qualification.
	low := "low"
	policy := selection.TaskPolicy{DefaultHarness: "browser", Harnesses: map[string]selection.TaskHarness{
		"browser": {DefaultModel: "chatgpt", Models: map[string]selection.TaskModel{
			"chatgpt": {Model: "controlled-model", DefaultEffort: &low},
		}},
	}}
	profiles := []selection.BrowserProfile{{ID: "controlled-fixture-v1", Executor: "browser", RuntimeModel: "controlled-model",
		ModelID: "controlled-model", DefaultEffort: "low", Efforts: []selection.BrowserEffort{{Requested: "low", Resolved: "low"}},
		Required: selection.RequiredControls{Model: true, Effort: true}}}
	principal := strings.Repeat("a", 64)
	capture, err := selectioncap.New().Resolve(policy, selection.ModelRequest{Effort: &low}, profiles, principal)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{now: 100}
	scope := account.Scope{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session"}
	owner, err := approvalcap.New(scope, &sync.Mutex{}, c)
	if err != nil {
		t.Fatal(err)
	}
	observation := approval.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: principal, ObservedAtMillis: 90, ExpiresAtMillis: 9000}
	grant, err := owner.Approve(context.Background(), "approval", 0, observation)
	if err != nil {
		t.Fatal(err)
	}
	source := model.BrowserSource{Observation: observation}
	if err := grant.WithCurrent(context.Background(), scope, "approval", observation, func(a account.Approval) error {
		source.Approval = a
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return fixture{*capture, source, owner, grant, c}
}

func prepare(t *testing.T, f fixture) model.BrowserCapture {
	t.Helper()
	captured, err := model.CaptureBrowser(f.capture, f.source, f.clock.now)
	if err != nil {
		t.Fatal(err)
	}
	return captured
}

func TestBrowserPortKeepsTheCaptureAndItsOriginalDeadline(t *testing.T) {
	f := existingOwners(t)
	var models client.BrowserModels = model.Client{}
	assistant, err := models.Correlate(f.capture, f.source.Approval, f.source.Observation, 100)
	if err != nil || assistant.Resolved() != prepare(t, f).Resolved() {
		t.Fatal(assistant, err)
	}
	if err := assistant.Recheck(101); err != nil {
		t.Fatal(err)
	}
	if err := assistant.Recheck(f.source.Observation.ExpiresAtMillis); err != domain.ErrApprovalStale {
		t.Fatal("recheck renewed the observation", err)
	}
	refused, err := models.Correlate(selection.Capture{}, f.source.Approval, f.source.Observation, 100)
	if refused != nil || err != model.Invalid {
		t.Fatal("refused correlation returned a model", refused, err)
	}
}
