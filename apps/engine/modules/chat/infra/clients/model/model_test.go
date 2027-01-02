package model_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	approvalcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	selectioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	modelclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/model"
)

type clock struct {
	now uint64
}

func (c *clock) NowMillis() uint64 { return c.now }

type fixture struct {
	capture selection.Capture
	source  modelclient.BrowserSource
	owner   *approvalcap.Capability
	grant   capabilityport.AccountGrant
	clock   *clock
}

func existingOwners(t *testing.T) fixture {
	t.Helper()
	// Same declaration shape as the existing controlled startup profile, passed
	// through the actual Browser app resolver. No native/provider qualification.
	low := "low"
	policy := selection.TaskPolicy{
		DefaultHarness: "browser",
		Harnesses: map[string]selection.TaskHarness{
			"browser": {
				DefaultModel: "chatgpt",
				Models: map[string]selection.TaskModel{
					"chatgpt": {Model: "controlled-model", DefaultEffort: &low},
				},
			},
		},
	}
	profiles := []selection.BrowserProfile{{
		ID:            "controlled-fixture-v1",
		Executor:      "browser",
		RuntimeModel:  "controlled-model",
		ModelID:       "controlled-model",
		DefaultEffort: "low",
		Efforts: []selection.BrowserEffort{{
			Requested: "low",
			Resolved:  "low",
		}},
		Required: selection.RequiredControls{
			Model:  true,
			Effort: true,
		},
	}}
	principal := strings.Repeat("a", 64)
	capture, err := selectioncap.New().Resolve(capabilityport.ResolveParams{
		Policy:    policy,
		Requested: selection.ModelRequest{Effort: &low},
		Profiles:  profiles,
		AccountID: principal,
	})
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{now: 100}
	scope := account.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
	}
	owner, err := approvalcap.New(scope, &sync.Mutex{}, c)
	if err != nil {
		t.Fatal(err)
	}
	observation := approval.AccountObservation{
		State:            "observed",
		Source:           "provider-session-v1",
		PrincipalKey:     principal,
		ObservedAtMillis: 90,
		ExpiresAtMillis:  9000,
	}
	grant, err := owner.Approve(context.Background(), capabilityport.ApproveParams{
		ApprovalID:       "approval",
		ExpectedRevision: 0,
		Observation:      observation,
	})
	if err != nil {
		t.Fatal(err)
	}
	source := modelclient.BrowserSource{Observation: observation}
	if err := grant.WithCurrent(context.Background(), capabilityport.WithCurrentParams{
		Scope:       scope,
		ApprovalID:  "approval",
		Observation: observation,
	}, func(a account.Approval) error {
		source.Approval = a
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return fixture{*capture, source, owner, grant, c}
}

func prepare(t *testing.T, f fixture) modelclient.BrowserCapture {
	t.Helper()
	captured, err := modelclient.CaptureBrowser(f.capture, f.source, f.clock.now)
	if err != nil {
		t.Fatal(err)
	}
	return captured
}
