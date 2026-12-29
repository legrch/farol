package settings

import "testing"

// Whatever kept a removal from being saved, neither this engine nor the next two
// starts serve the folder, though nobody tells them of it.
func TestARemovalThatIsNotSavedOutlivesARelaunch(t *testing.T) {
	for name, fail := range map[string]func(*Service, *world){
		"a save that failed":              func(_ *Service, w *world) { w.save = errPort },
		"a save that is not read back":    func(_ *Service, w *world) { w.submit, w.loads = errPort, 2 },
		"a withdrawal that failed too":    func(_ *Service, w *world) { w.withdraw, w.save = errPort, errPort },
		"a writer that is lost":           func(s *Service, _ *world) { s.lose() },
		"a writer lost during the change": func(s *Service, w *world) { w.on = map[string]func(){"withdraw": s.lose} },
	} {
		t.Run(name, func(t *testing.T) {
			saved := verified(t)
			s, w := open(t, saved)
			fail(s, w)
			w.served = true
			if got := owned(t, s, removal); got.Status == Done || got.Code != codeWriteFailed && got.Code != codeUnavailable || !got.Withheld || w.served {
				t.Fatal(got.Status, got.Code, got.Withheld)
			}
			// The disk may hold either document after an unknown write: the old one.
			w.file = saved
			withheld(t, relaunch(t, w), w, true)
			s = relaunch(t, w)
			withheld(t, s, w, true)
			if got := owned(t, s, removal); got.Status != Done {
				t.Fatal(got.Code)
			}
			withheld(t, s, w, false)
			withheld(t, relaunch(t, w), w, false)
		})
	}
}
