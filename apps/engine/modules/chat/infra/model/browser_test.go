package model_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/approval"
	appmodel "github.com/legrch/farol/apps/engine/modules/chat/app/services/selection"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	modelruntime "github.com/legrch/farol/apps/engine/modules/chat/infra/model"
)

type clock struct{ now uint64 }

func (c *clock) NowMillis() uint64 { return c.now }

type fixture struct {
	capture client.ModelSelectionCapture
	source  modelruntime.BrowserSource
	owner   *approval.Service
	grant   *approval.Grant
	clock   *clock
}

func existingOwners(t *testing.T) fixture {
	t.Helper()
	// Same declaration shape as the existing controlled startup profile, passed
	// through the actual Browser app resolver. No native/provider qualification.
	low := "low"
	policy := client.ModelPolicy{DefaultHarness: "browser", Harnesses: map[string]client.ModelHarnessPolicy{
		"browser": {DefaultModel: "chatgpt", Models: map[string]client.ConfiguredModel{
			"chatgpt": {Model: "controlled-model", DefaultEffort: &low},
		}},
	}}
	profiles := []client.BrowserModelProfile{{ID: "controlled-fixture-v1", Executor: "browser", RuntimeModel: "controlled-model",
		ModelID: "controlled-model", DefaultEffort: "low", Efforts: []client.BrowserModelEffort{{Requested: "low", Resolved: "low"}},
		Required: selection.RequiredControls{Model: true, Effort: true}}}
	principal := strings.Repeat("a", 64)
	capture, err := appmodel.Resolve(intent.SHA256{}, policy, client.ModelRequest{Effort: &low}, profiles, principal)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{now: 100}
	scope := client.AccountScope{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session"}
	owner, err := approval.New(scope, gate.New(), c)
	if err != nil {
		t.Fatal(err)
	}
	observation := domainapproval.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: principal, ObservedAtMillis: 90, ExpiresAtMillis: 9000}
	minted, err := owner.Approve(context.Background(), approval.ApproveCommand{ApprovalID: "approval", ExpectedRevision: 0, Observation: observation})
	if err != nil {
		t.Fatal(err)
	}
	grant := minted.Grant
	source := modelruntime.BrowserSource{Observation: observation}
	if err := grant.WithCurrent(context.Background(), scope, "approval", observation, func(a client.AccountApproval) error {
		source.Approval = a
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return fixture{*capture, source, owner, grant, c}
}

func prepare(t *testing.T, f fixture) modelruntime.BrowserCapture {
	t.Helper()
	captured, err := modelruntime.CaptureBrowser(f.capture, f.source, f.clock.now)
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
	if err := modelruntime.RecheckBrowser(captured, f.capture, f.source, 101); err != nil {
		t.Fatal(err)
	}
}

func TestExactBrowserOwnerAndMappingRecheck(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*client.ModelSelectionCapture, *modelruntime.BrowserSource)
	}{
		{"configuration", func(c *client.ModelSelectionCapture, _ *modelruntime.BrowserSource) {
			c.Resolution.ConfigSHA256 = strings.Repeat("b", 64)
		}},
		{"profile", func(c *client.ModelSelectionCapture, _ *modelruntime.BrowserSource) {
			c.Resolution.TranslationID = "new-profile"
		}},
		{"model", func(c *client.ModelSelectionCapture, _ *modelruntime.BrowserSource) {
			c.Selection.ModelID = "new-model"
			c.Resolution.Resolved = c.Selection
		}},
		{"effort", func(c *client.ModelSelectionCapture, _ *modelruntime.BrowserSource) {
			c.Selection.Effort = "high"
			c.Resolution.Resolved = c.Selection
		}},
		{"mode", func(c *client.ModelSelectionCapture, _ *modelruntime.BrowserSource) {
			c.Selection.Mode = "pro"
			c.Resolution.Resolved = c.Selection
			c.Required.Mode = true
		}},
		{"requested alias", func(c *client.ModelSelectionCapture, _ *modelruntime.BrowserSource) {
			c.Resolution.RequestedAlias = "new-alias"
		}},
		{"requested effort", func(c *client.ModelSelectionCapture, _ *modelruntime.BrowserSource) {
			c.Resolution.RequestedEffort = "high"
		}},
		{"required controls", func(c *client.ModelSelectionCapture, _ *modelruntime.BrowserSource) { c.Required.Effort = false }},
		{"account", func(c *client.ModelSelectionCapture, s *modelruntime.BrowserSource) {
			c.Selection.AccountID = strings.Repeat("b", 64)
			c.Resolution.Resolved = c.Selection
			s.Approval.PrincipalKey = c.Selection.AccountID
			s.Observation.PrincipalKey = c.Selection.AccountID
		}},
		{"profile owner", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) {
			s.Approval.Scope.ProfileID = "new-profile"
		}},
		{"backend incarnation", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) {
			s.Approval.Scope.BackendGeneration = "new-backend"
		}},
		{"owner", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) {
			s.Approval.Scope.OwnerID = "new-owner"
		}},
		{"session", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) {
			s.Approval.Scope.SessionID = "new-session"
		}},
		{"approval", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) {
			s.Approval.ApprovalID = "new-approval"
		}},
		{"epoch", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) { s.Approval.Revision++ }},
		{"renewed observation", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) {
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
			if err := modelruntime.RecheckBrowser(original, current, source, 101); err != modelruntime.Changed {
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
		edit func(*client.ModelSelectionCapture, *modelruntime.BrowserSource)
	}{
		{"empty mapping", func(c *client.ModelSelectionCapture, _ *modelruntime.BrowserSource) {
			*c = client.ModelSelectionCapture{}
		}},
		{"legacy no resolution", func(c *client.ModelSelectionCapture, _ *modelruntime.BrowserSource) {
			c.Resolution = selection.ModelResolution{}
		}},
		{"unknown account", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) { s.Observation.State = "unknown" }},
		{"opaque nonprincipal", func(c *client.ModelSelectionCapture, s *modelruntime.BrowserSource) {
			c.Selection.AccountID = "opaque-account"
			c.Resolution.Resolved = c.Selection
			s.Approval.PrincipalKey = c.Selection.AccountID
			s.Observation.PrincipalKey = c.Selection.AccountID
		}},
		{"foreign approval", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) {
			s.Approval.PrincipalKey = strings.Repeat("b", 64)
		}},
		{"foreign observation", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) {
			s.Observation.PrincipalKey = strings.Repeat("b", 64)
		}},
		{"no epoch", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) { s.Approval.Revision = 0 }},
		{"no original owner", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) { s.Approval.Scope.OwnerID = "" }},
		{"wrong observation source", func(_ *client.ModelSelectionCapture, s *modelruntime.BrowserSource) {
			s.Observation.Source = "model/list"
		}},
		{"direct route", func(c *client.ModelSelectionCapture, _ *modelruntime.BrowserSource) {
			c.Selection.Provider = "openai"
			c.Resolution.Resolved = c.Selection
		}},
		{"tools", func(c *client.ModelSelectionCapture, _ *modelruntime.BrowserSource) {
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
			if _, err := modelruntime.CaptureBrowser(f.capture, f.source, 100); err != modelruntime.Invalid {
				t.Fatalf("invalid source accepted: %v", err)
			}
		})
	}
	if err := modelruntime.RecheckBrowser(modelruntime.BrowserCapture{}, client.ModelSelectionCapture{}, modelruntime.BrowserSource{}, 100); err != modelruntime.Invalid {
		t.Fatal("empty original accepted")
	}
}

func TestOriginalObservationCannotRefreshCapturedModelLifetime(t *testing.T) {
	f := existingOwners(t)
	captured := prepare(t, f)
	for _, now := range []uint64{0, 89, 5091, 9000, 1 << 53} {
		if err := modelruntime.RecheckBrowser(captured, f.capture, f.source, now); err != domainapproval.Stale {
			t.Fatalf("invalid/stale time %d accepted: %v", now, err)
		}
	}
	if err := modelruntime.RecheckBrowser(captured, f.capture, f.source, 5090); err != nil {
		t.Fatal("inclusive maximum observation age incorrectly rejected")
	}
}

func TestModelsCaptureNeverReplacesPrivateAccountGrant(t *testing.T) {
	f := existingOwners(t)
	captured := prepare(t, f)
	if _, err := f.owner.Revoke(context.Background(), approval.RevokeCommand{ExpectedRevision: f.source.Approval.Revision}); err != nil {
		t.Fatal(err)
	}
	// The detached correlation has no IO and cannot observe withdrawal itself.
	// Actual admission still uses the same original private account owner.
	if err := modelruntime.RecheckBrowser(captured, f.capture, f.source, 100); err != nil {
		t.Fatal(err)
	}
	called := false
	err := f.grant.WithCurrent(context.Background(), f.source.Approval.Scope, f.source.Approval.ApprovalID, f.source.Observation,
		func(client.AccountApproval) error { called = true; return nil })
	if err != domainapproval.Stale || called {
		t.Fatal("detached models pin replaced original revoked account authority")
	}
}

func TestBrowserModelPinKeepsActualEstimateProvenanceAndUnknownDimensions(t *testing.T) {
	f := existingOwners(t)
	captured := prepare(t, f)
	digest := strings.Repeat("c", 64)
	estimate := selection.Estimate{Source: "controlled-estimator", Version: "v1", InputTokens: selection.Quantity{Known: true, Value: 3}}
	e, err := selection.CaptureEstimate(captured.Resolved(), digest, selection.EstimateObservation{Qualified: true, ObservedAtMillis: 100, ExpiresAtMillis: 200}, estimate)
	if err != nil {
		t.Fatal(err)
	}
	ctx := selection.EstimateContext{Selection: captured.Resolved(), InputDigest: digest, Source: estimate.Source, Version: estimate.Version, NowMillis: 101}
	if err := selection.CheckCurrentBudget(e, ctx, selection.Budget{MaxInputTokens: selection.Quantity{Known: true, Value: 3}}); err != nil {
		t.Fatal(err)
	}
	if e.Snapshot().Selection != captured.Resolved().Pin() || e.Snapshot().Estimate.OutputTokens.Known || e.Snapshot().Estimate.CostMicrounits.Known {
		t.Fatal("estimate lost selection or invented missing dimensions")
	}
	for _, edit := range []func(*selection.EstimateContext){
		func(c *selection.EstimateContext) { c.InputDigest = strings.Repeat("d", 64) },
		func(c *selection.EstimateContext) { c.Source = "different-estimator" },
		func(c *selection.EstimateContext) { c.Version = "v2" },
		func(c *selection.EstimateContext) { c.NowMillis = 200 },
	} {
		current := ctx
		edit(&current)
		if selection.CheckCurrentBudget(e, current, selection.Budget{}) == nil {
			t.Fatal("foreign/stale estimate accepted without an explicit numeric limit")
		}
	}
	if selection.CheckCurrentBudget(e, ctx, selection.Budget{MaxOutputTokens: selection.Quantity{Known: true, Value: 0}}) == nil {
		t.Fatal("unknown output estimate manufactured zero")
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
			if err := modelruntime.RecheckBrowser(captured, f.capture, f.source, 101); err != nil {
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
	policy := client.ModelPolicy{DefaultHarness: "browser", Harnesses: map[string]client.ModelHarnessPolicy{
		"browser": {DefaultModel: "chatgpt", Models: map[string]client.ConfiguredModel{
			"chatgpt": {Model: "controlled-model"},
		}},
	}}
	profile := client.BrowserModelProfile{ID: "no-effort-profile", Executor: "browser", RuntimeModel: "controlled-model",
		ModelID: "controlled-model", Required: selection.RequiredControls{Model: true}}
	for _, efforts := range [][]client.BrowserModelEffort{nil, {}} {
		profile.Efforts = efforts
		capture, err := appmodel.Resolve(intent.SHA256{}, policy, client.ModelRequest{}, []client.BrowserModelProfile{profile}, strings.Repeat("a", 64))
		if capture != nil || err != appmodel.ProfileInvalid {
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
	if _, err := modelruntime.CaptureBrowser(f.capture, f.source, 100); err != modelruntime.Invalid {
		t.Fatal("adapter manufactured a default for a capture the old producer cannot create")
	}
}

func TestBrowserPortKeepsTheCaptureAndItsOriginalDeadline(t *testing.T) {
	f := existingOwners(t)
	var models client.BrowserModels = modelruntime.Browser{}
	model, err := models.Correlate(f.capture, f.source.Approval, f.source.Observation, 100)
	if err != nil || model.Resolved() != prepare(t, f).Resolved() {
		t.Fatal(model, err)
	}
	if err := model.Recheck(101); err != nil {
		t.Fatal(err)
	}
	if err := model.Recheck(f.source.Observation.ExpiresAtMillis); err != domainapproval.Stale {
		t.Fatal("recheck renewed the observation", err)
	}
	refused, err := models.Correlate(client.ModelSelectionCapture{}, f.source.Approval, f.source.Observation, 100)
	if refused != nil || err != modelruntime.Invalid {
		t.Fatal("refused correlation returned a model", refused, err)
	}
}
