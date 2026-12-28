package update

import (
	"encoding/json"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// A button keeps the identity displayed with its offer, even after a new build appears.
func TestStaleOfferChoicesHaveNoEffect(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		f.offered()
		old := f.offer
		check := f.command("check")
		f.answer(rules.Publish, doneBody)
		next := map[string]any{"result": "found", "found": map[string]any{"available": true, "version": "2.0.0", "buildId": digest, "choices": map[string]any{"read": true}}}
		f.answer(rules.Discover, next)
		f.answer(rules.Publish, doneBody)
		is(t, result(t, check), "ok", "")
		current := f.offer
		if old == "" || current == "" || old == current {
			t.Fatal("offers did not change")
		}
		before, _ := json.Marshal(f.state())
		for _, name := range []string{"download", "skip", "later"} {
			choice := f.start("release.update."+name, deadlined(map[string]any{"offer": old}))
			is(t, result(t, choice), "ok", "")
			if f.poll() != nil {
				t.Fatalf("%s produced an effect", name)
			}
			after, _ := json.Marshal(f.state())
			if string(before) != string(after) {
				t.Fatalf("%s changed state", name)
			}
		}
	})
}
