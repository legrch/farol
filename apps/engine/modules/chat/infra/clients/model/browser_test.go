package model_test

import (
	"context"
	"strings"
	"sync"
	"testing"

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

func TestBrowserCaptureConsumesExistingResolverAndOriginalAccountOwner(t *testing.T) {
	f := existingOwners(t)
	captured := prepare(t, f)
	pin := captured.Resolved().Pin()
	if captured.Capture() != f.capture || captured.Source() != f.source ||
		pin.Route != (selection.Route{Provider: "farol", Backend: selection.BrowserChat, Billing: selection.Plan}) ||
		pin.AccountID != f.source.Approval.PrincipalKey || pin.Epoch != f.source.Approval.Revision ||
		pin.Revision != f.capture.Resolution.ConfigSHA256 || pin.Model != f.capture.Selection.ModelID ||
		pin.Effort != "low" || pin.CapabilityRevision != f.capture.Resolution.TranslationID {
		t.Fatal("actual app/account/profile identity was not retained")
	}
	caps := captured.Resolved().Capabilities()
	if caps.Text != selection.Yes || caps.Image != selection.Unknown || caps.Tools != selection.Unknown ||
		caps.Provenance != "farol-browser-text-turn-v1" {
		t.Fatal("software text support fabricated another capability or entitlement")
	}
	if err := model.RecheckBrowser(captured, f.capture, f.source, 101); err != nil {
		t.Fatal(err)
	}
}

func TestExactBrowserOwnerAndMappingRecheck(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*selection.Capture, *model.BrowserSource)
	}{
		{"configuration", func(c *selection.Capture, _ *model.BrowserSource) {
			c.Resolution.ConfigSHA256 = strings.Repeat("b", 64)
		}},
		{"profile", func(c *selection.Capture, _ *model.BrowserSource) {
			c.Resolution.TranslationID = "new-profile"
		}},
		{"model", func(c *selection.Capture, _ *model.BrowserSource) {
			c.Selection.ModelID = "new-model"
			c.Resolution.Resolved = c.Selection
		}},
		{"effort", func(c *selection.Capture, _ *model.BrowserSource) {
			c.Selection.Effort = "high"
			c.Resolution.Resolved = c.Selection
		}},
		{"mode", func(c *selection.Capture, _ *model.BrowserSource) {
			c.Selection.Mode = "pro"
			c.Resolution.Resolved = c.Selection
			c.Required.Mode = true
		}},
		{"requested alias", func(c *selection.Capture, _ *model.BrowserSource) {
			c.Resolution.RequestedAlias = "new-alias"
		}},
		{"requested effort", func(c *selection.Capture, _ *model.BrowserSource) {
			c.Resolution.RequestedEffort = "high"
		}},
		{"required controls", func(c *selection.Capture, _ *model.BrowserSource) { c.Required.Effort = false }},
		{"account", func(c *selection.Capture, s *model.BrowserSource) {
			c.Selection.AccountID = strings.Repeat("b", 64)
			c.Resolution.Resolved = c.Selection
			s.Approval.PrincipalKey = c.Selection.AccountID
			s.Observation.PrincipalKey = c.Selection.AccountID
		}},
		{"profile owner", func(_ *selection.Capture, s *model.BrowserSource) {
			s.Approval.Scope.ProfileID = "new-profile"
		}},
		{"backend incarnation", func(_ *selection.Capture, s *model.BrowserSource) {
			s.Approval.Scope.BackendGeneration = "new-backend"
		}},
		{"owner", func(_ *selection.Capture, s *model.BrowserSource) {
			s.Approval.Scope.OwnerID = "new-owner"
		}},
		{"session", func(_ *selection.Capture, s *model.BrowserSource) {
			s.Approval.Scope.SessionID = "new-session"
		}},
		{"approval", func(_ *selection.Capture, s *model.BrowserSource) {
			s.Approval.ApprovalID = "new-approval"
		}},
		{"epoch", func(_ *selection.Capture, s *model.BrowserSource) { s.Approval.Revision++ }},
		{"renewed observation", func(_ *selection.Capture, s *model.BrowserSource) {
			s.Observation.ObservedAtMillis++
			s.Observation.ExpiresAtMillis++
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := existingOwners(t)
			original := prepare(t, f)
			before := original
			current, source := f.capture, f.source
			tc.edit(&current, &source)
			if err := model.RecheckBrowser(original, current, source, 101); err != model.Changed {
				t.Fatalf("changed owner/mapping accepted: %v", err)
			}
			if original != before {
				t.Fatal("recheck retargeted the original value")
			}
		})
	}
}

func TestNoSourceDefaultsOrAuthorityFabrication(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*selection.Capture, *model.BrowserSource)
	}{
		{"empty mapping", func(c *selection.Capture, _ *model.BrowserSource) {
			*c = selection.Capture{}
		}},
		{"legacy no resolution", func(c *selection.Capture, _ *model.BrowserSource) {
			c.Resolution = selection.ModelResolution{}
		}},
		{"unknown account", func(_ *selection.Capture, s *model.BrowserSource) { s.Observation.State = "unknown" }},
		{"opaque nonprincipal", func(c *selection.Capture, s *model.BrowserSource) {
			c.Selection.AccountID = "opaque-account"
			c.Resolution.Resolved = c.Selection
			s.Approval.PrincipalKey = c.Selection.AccountID
			s.Observation.PrincipalKey = c.Selection.AccountID
		}},
		{"foreign approval", func(_ *selection.Capture, s *model.BrowserSource) {
			s.Approval.PrincipalKey = strings.Repeat("b", 64)
		}},
		{"foreign observation", func(_ *selection.Capture, s *model.BrowserSource) {
			s.Observation.PrincipalKey = strings.Repeat("b", 64)
		}},
		{"no epoch", func(_ *selection.Capture, s *model.BrowserSource) { s.Approval.Revision = 0 }},
		{"no original owner", func(_ *selection.Capture, s *model.BrowserSource) { s.Approval.Scope.OwnerID = "" }},
		{"wrong observation source", func(_ *selection.Capture, s *model.BrowserSource) {
			s.Observation.Source = "model/list"
		}},
		{"direct route", func(c *selection.Capture, _ *model.BrowserSource) {
			c.Selection.Provider = "openai"
			c.Resolution.Resolved = c.Selection
		}},
		{"tools", func(c *selection.Capture, _ *model.BrowserSource) {
			c.Selection.ToolsEnabled = true
			c.Selection.ConnectorID = "connector"
			c.Selection.ConnectorGrantID = "grant"
			c.Resolution.Resolved = c.Selection
			c.Required.Connector = true
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := existingOwners(t)
			tc.edit(&f.capture, &f.source)
			if _, err := model.CaptureBrowser(f.capture, f.source, 100); err != model.Invalid {
				t.Fatalf("invalid source accepted: %v", err)
			}
		})
	}
	if err := model.RecheckBrowser(model.BrowserCapture{}, selection.Capture{}, model.BrowserSource{}, 100); err != model.Invalid {
		t.Fatal("empty original accepted")
	}
}

func TestOriginalObservationCannotRefreshCapturedModelLifetime(t *testing.T) {
	f := existingOwners(t)
	captured := prepare(t, f)
	for _, now := range []uint64{0, 89, 5091, 9000, 1 << 53} {
		if err := model.RecheckBrowser(captured, f.capture, f.source, now); err != approval.Stale {
			t.Fatalf("invalid/stale time %d accepted: %v", now, err)
		}
	}
	if err := model.RecheckBrowser(captured, f.capture, f.source, 5090); err != nil {
		t.Fatal("inclusive maximum observation age incorrectly rejected")
	}
}

func TestModelsCaptureNeverReplacesPrivateAccountGrant(t *testing.T) {
	f := existingOwners(t)
	captured := prepare(t, f)
	if _, err := f.owner.Revoke(context.Background(), f.source.Approval.Revision); err != nil {
		t.Fatal(err)
	}
	// The detached correlation has no IO and cannot observe withdrawal itself.
	// Actual admission still uses the same original private account owner.
	if err := model.RecheckBrowser(captured, f.capture, f.source, 100); err != nil {
		t.Fatal(err)
	}
	called := false
	err := f.grant.WithCurrent(context.Background(), f.source.Approval.Scope, f.source.Approval.ApprovalID, f.source.Observation,
		func(account.Approval) error { called = true; return nil })
	if err != approval.Stale || called {
		t.Fatal("detached models pin replaced original revoked account authority")
	}
}

func TestDetachedCopiesAndParallelRechecksDoNotRetargetCapture(t *testing.T) {
	f := existingOwners(t)
	captured := prepare(t, f)
	copyCapture, copySource := captured.Capture(), captured.Source()
	copyCapture.Selection.ModelID = "caller-change"
	copySource.Approval.Revision++
	if captured.Capture() != f.capture || captured.Source() != f.source {
		t.Fatal("getters share mutable account or mapping state")
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if err := model.RecheckBrowser(captured, f.capture, f.source, 101); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestOriginalBrowserResolverRefusesAbsentEffortInsteadOfManufacturingDefault(t *testing.T) {
	// Models' generic catalogue can represent a no-effort model, but the actual
	// current Browser app/port cannot produce such a capture. Keep that boundary
	// explicit rather than widening the old producer through a consumer adapter.
	policy := selection.TaskPolicy{DefaultHarness: "browser", Harnesses: map[string]selection.TaskHarness{
		"browser": {DefaultModel: "chatgpt", Models: map[string]selection.TaskModel{
			"chatgpt": {Model: "controlled-model"},
		}},
	}}
	profile := selection.BrowserProfile{ID: "no-effort-profile", Executor: "browser", RuntimeModel: "controlled-model",
		ModelID: "controlled-model", Required: selection.RequiredControls{Model: true}}
	for _, efforts := range [][]selection.BrowserEffort{nil, {}} {
		profile.Efforts = efforts
		capture, err := selectioncap.New().Resolve(policy, selection.ModelRequest{}, []selection.BrowserProfile{profile}, strings.Repeat("a", 64))
		if capture != nil || err == nil || err.Error() != "CHAT_MODEL_PROFILE_INVALID" {
			t.Fatalf("original Browser app manufactured an absent effort: capture=%v, error=%v", capture, err)
		}
	}
	f := existingOwners(t)
	f.capture.Selection.Effort = ""
	f.capture.Resolution.Resolved = f.capture.Selection
	f.capture.Resolution.RequestedEffort = ""
	f.capture.Required.Effort = false
	if f.capture.Selection.Valid() {
		t.Fatal("existing Browser port unexpectedly accepted an absent effort")
	}
	if _, err := model.CaptureBrowser(f.capture, f.source, 100); err != model.Invalid {
		t.Fatal("adapter manufactured a default for a capture the old producer cannot create")
	}
}

func TestBrowserPortKeepsTheCaptureAndItsOriginalDeadline(t *testing.T) {
	f := existingOwners(t)
	var models client.BrowserModels = model.Browser{}
	assistant, err := models.Correlate(f.capture, f.source.Approval, f.source.Observation, 100)
	if err != nil || assistant.Resolved() != prepare(t, f).Resolved() {
		t.Fatal(assistant, err)
	}
	if err := assistant.Recheck(101); err != nil {
		t.Fatal(err)
	}
	if err := assistant.Recheck(f.source.Observation.ExpiresAtMillis); err != approval.Stale {
		t.Fatal("recheck renewed the observation", err)
	}
	refused, err := models.Correlate(selection.Capture{}, f.source.Approval, f.source.Observation, 100)
	if refused != nil || err != model.Invalid {
		t.Fatal("refused correlation returned a model", refused, err)
	}
}
