package settings

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestAStopIsRefusedUntilItsIntentAndUnknownAfter(t *testing.T) {
	stopped := func(d *document.Object) (*document.Object, error) {
		return d.With("revision", d.Count("revision")+1).With("setup.connect.configured", false), nil
	}
	for name, row := range map[string]struct {
		fail   func(*world, *StopCommand)
		status Status
		order  string
	}{
		"committed":     {func(*world, *StopCommand) {}, Done, "intent save"},
		"another state": {func(_ *world, c *StopCommand) { c.Selection.ExpectedRevision++ }, Refused, ""},
		"not current":   {func(_ *world, c *StopCommand) { c.Current = func() bool { return false } }, Refused, ""},
		"nothing to stop": {func(_ *world, c *StopCommand) {
			c.Rule = func(d *document.Object) (*document.Object, error) { return d, nil }
		}, Refused, ""},
		"lost intent": {func(w *world, c *StopCommand) {
			c.Admit = func(context.Context, journal.StopSettingsPlan) error { return errPort }
		}, Unknown, ""},
		"not written": {func(w *world, _ *StopCommand) { w.save = errPort }, Refused, "intent"},
		"lost write":  {func(w *world, _ *StopCommand) { w.submit = errPort }, Unknown, "intent save"},
	} {
		s, w := open(t, verified(t))
		d := w.file
		command := StopCommand{
			Selection: rules.Selection{EffectID: "e", ExpectedRevision: 1, ExpectedDigest: rules.DocumentDigest(d),
				ComputerGeneration: 1, ConnectorGeneration: 1, ConsentDigest: rules.ConsentDigest(d)},
			Rule:    stopped,
			Current: func() bool { return true },
			Admit: func(context.Context, journal.StopSettingsPlan) error {
				w.asked = append(w.asked, "intent")
				return nil
			},
		}
		row.fail(w, &command)
		result, err := s.Stop(context.Background(), command)
		if err != nil {
			t.Fatal(err)
		}
		if order := w.order(); result.Status != row.status || order != row.order {
			t.Error(name, result.Status, order)
		}
		if (result.Status == Done) != (result.Receipt.EffectID == "e") {
			t.Error(name, "receipt")
		}
	}
}

// unsettled is a saved document whose connector start came to no known end.
func unsettled(t *testing.T) *document.Object {
	t.Helper()
	sha := strings.Repeat("c", 64)
	runtime, err := document.Decode([]byte(`{"state":"outcome_unknown","runtimeGeneration":"` + sha + `","computerGeneration":1,"buildId":"` + sha +
		`","connectorGeneration":1,"observedAt":"2026-12-23T00:00:00.000Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	d := verified(t)
	d, err = document.Parse(d.With("connectors.secureMcp.generation", uint64(1)).With("connectors.secureMcp.runtime", runtime).
		With("setup.connect.outcomeUnknown", true))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func settle(t *testing.T, s *Service) Outcome {
	t.Helper()
	result, err := s.Settle(context.Background(), SettleCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return result.Outcome
}

func TestSettleWritesTheStopOfAnUnknownRuntimeOnce(t *testing.T) {
	s, w := open(t, unsettled(t))
	got := settle(t, s)
	outcome(t, got, Done, "")
	if rules.Uncertain(got.Document) || got.Document.Get("connectors.secureMcp.runtime") != nil ||
		got.Document.Count("revision") != 2 || !document.Same(got.Document, w.file) {
		t.Fatal(got.Document.Count("revision"), w.order())
	}
	w.asked = nil
	outcome(t, settle(t, s), Done, "")
	if w.order() != "" {
		t.Fatal("written again")
	}
}

func TestSettleThatWritesNothingLeavesTheUnknown(t *testing.T) {
	saved := unsettled(t)
	s, w := open(t, saved)
	w.save = errPort
	got := settle(t, s)
	outcome(t, got, Refused, "SETTINGS_WRITE_FAILED")
	if !rules.Unsettled(got.Document) || w.file != saved {
		t.Fatal("moved")
	}
}

// Only a fresh start says anything about the run before it.
func TestOnlyAFreshStartSettlesAtTheLoad(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		w := &world{t: t, file: unsettled(t)}
		s := New(Dependencies{Documents: w, History: w, NewID: func() string { return computerID }})
		result, err := s.Initialize(context.Background(), InitializeCommand{Fresh: fresh})
		if err != nil {
			t.Fatal(err)
		}
		outcome(t, result.Outcome, Done, "")
		if rules.Unsettled(result.Document) == fresh || rules.Unsettled(w.file) == fresh {
			t.Fatal("fresh", fresh)
		}
	}
}

func TestSettleWithoutADocumentIsRefused(t *testing.T) {
	w := &world{t: t, loads: 1}
	s, _ := initialize(t, w)
	outcome(t, settle(t, s), Refused, "SETTINGS_UNAVAILABLE")
}
