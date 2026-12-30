package settings

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

var chosenDigest, otherDigest = strings.Repeat("a", 64), strings.Repeat("d", 64)

// measuredOf is what a check of the Codex with that digest says of the controls.
func measuredOf(digest string, message bool) *settings.Controls {
	controls := &settings.Controls{ExecutableSHA256: digest}
	if message {
		controls.Message = &settings.Control{Kind: "codex-message-schema/v1", Protocol: "codex-app-server/v2",
			BaseSchemaSHA256: strings.Repeat("e", 64), SchemaSHA256: otherDigest}
	}
	return controls
}

func enable(t *testing.T, s *Service) {
	t.Helper()
	if _, err := s.Enable(t.Context(), EnableCommand{On: true}); err != nil {
		t.Fatal(err)
	}
}

// recordHost states a bare host and its controls in the same writer turn.
func recordHost(t *testing.T, s *Service, controls *settings.Controls) Outcome {
	t.Helper()
	host := settings.Host{ExecutablePath: "/x/codex", ExecutableSHA256: controls.ExecutableSHA256, Version: "1.2.3", Protocol: "codex-app-server/v2",
		SchemaSHA256: strings.Repeat("b", 64), BuildID: strings.Repeat("c", 64)}
	return change(t, s, ChangeCommand{Rule: settings.RecordHost(host, "2030-01-01T00:00:00.000Z"), Saved: host.Replaces, Host: true, Beside: s.beside(controls)})
}

func provenOf(t *testing.T, s *Service) *settings.Controls {
	t.Helper()
	result, err := s.Held(t.Context(), HeldQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return result.Controls
}

// What a recorded host says of the further controls travels with the publications of
// a launch that may control tasks, and of no other.
func TestMeasuredControlsTravelBesideTheSavedFacts(t *testing.T) {
	off, w, offCheck, _ := choosing(t, verified(t))
	if provenOf(t, off) != nil {
		t.Fatal("something was invented")
	}
	offCheck.answer = handing("/x/codex", chosenDigest)
	if got := applies(t, pick(t, off, "/x/codex")); got.Status != connector.RecordDone || got.Code != "" {
		t.Fatal(got)
	}
	if _, err := off.Publish(t.Context(), PublishCommand{}); err != nil || w.carried != nil || off.behind() {
		t.Fatal("a launch without control published a proof", w.carried, err)
	}
	if got := provenOf(t, off); got == nil || got.ExecutableSHA256 != chosenDigest || got.Message == nil {
		t.Fatalf("held %+v", got)
	}

	s, w, p, _ := choosing(t, verified(t))
	enable(t, s)
	if s.behind() {
		t.Fatal("something was invented")
	}
	p.answer = handing("/x/codex", chosenDigest)
	if got := applies(t, pick(t, s, "/x/codex")); got.Status != connector.RecordDone || got.Code != "" {
		t.Fatal(got)
	}
	if got := w.carried; got == nil || got.ExecutableSHA256 != chosenDigest || got.Message == nil || got.Message.SchemaSHA256 != otherDigest || got.Interrupt != nil || s.behind() {
		t.Fatalf("published %+v", got)
	}
	// The same measurement again owes nothing.
	first := w.carried
	if s.beside(measuredOf(chosenDigest, true))(); s.behind() || !provenOf(t, s).Same(first) {
		t.Fatal("moved")
	}
	// A check that proves nothing withdraws what an earlier one proved, and still
	// says that this Codex was asked.
	p.answer.Controls = *measuredOf(chosenDigest, false)
	if got := applies(t, pick(t, s, "/x/codex")); got.Status != connector.RecordDone || got.Code != "" {
		t.Fatal(got)
	}
	if got := w.carried; got == nil || got.ExecutableSHA256 != chosenDigest || got.Message != nil || s.behind() {
		t.Fatalf("a withdrawn proof stayed published %+v", got)
	}
}

// A publication that nobody acknowledged carried nothing.
func TestAMeasurementIsCarriedOnlyByAnAcknowledgedPublication(t *testing.T) {
	s, w := open(t, verified(t))
	behind(s, "a")
	w.gone = true
	if _, err := s.Publish(t.Context(), PublishCommand{}); err != nil || w.carried == nil || !s.behind() {
		t.Fatal("a publication to nobody counted", err)
	}
	w.gone = false
	if _, err := s.Publish(t.Context(), PublishCommand{}); err != nil || s.behind() {
		t.Fatal("an acknowledged publication did not count", err)
	}
}
