package model_test

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	modelclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/model"
)

func TestBrowserCaptureConsumesExistingResolverAndOriginalAccountOwner(t *testing.T) {
	f := existingOwners(t)
	captured := prepare(t, f)
	pin := captured.Resolved().Pin()
	if pin.Route != (selection.Route{
		Provider: "farol",
		Backend:  selection.BrowserChat,
		Billing:  selection.Plan,
	}) ||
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
	if err := modelclient.RecheckBrowser(captured, f.capture, f.source, 101); err != nil {
		t.Fatal(err)
	}
}
