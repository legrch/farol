package settings

import (
	"context"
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
