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
		revision uint64
		fail     func(*world, *StopWriter)
		status   Status
		order    string
	}{
		"committed":     {1, func(*world, *StopWriter) {}, Done, "intent save"},
		"another state": {2, func(*world, *StopWriter) {}, Refused, ""},
		"not current":   {1, func(_ *world, c *StopWriter) { c.Current = func() bool { return false } }, Refused, ""},
		"nothing to stop": {1, func(_ *world, c *StopWriter) {
			c.Rule = func(d *document.Object) (*document.Object, error) { return d, nil }
		}, Refused, ""},
		"lost intent": {1, func(w *world, c *StopWriter) {
			c.Admit = func(context.Context, journal.StopSettingsPlan) error { return errPort }
		}, Unknown, ""},
		"not written": {1, func(w *world, _ *StopWriter) { w.save = errPort }, Refused, "intent"},
		"lost write":  {1, func(w *world, _ *StopWriter) { w.submit = errPort }, Unknown, "intent save"},
	} {
		s, w := open(t, verified(t))
		d := w.file
		command := StopCommand{
			Selection: rules.Selection{EffectID: "e", ExpectedRevision: row.revision, ExpectedDigest: rules.DocumentDigest(d),
				ComputerGeneration: 1, ConnectorGeneration: 1, ConsentDigest: rules.ConsentDigest(d)},
		}
		writer := StopWriter{
			Settings: s,
			Rule:     stopped,
			Current:  func() bool { return true },
			Admit: func(context.Context, journal.StopSettingsPlan) error {
				w.asked = append(w.asked, "intent")
				return nil
			},
		}
		row.fail(w, &writer)
		result, err := writer.Stop(context.Background(), command)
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
