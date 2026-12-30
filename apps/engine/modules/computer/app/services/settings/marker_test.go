package settings

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Each test runs in a bubble with a clock of its own, which also refuses to end
// while a call to the mark is still under way.

// marks checks what was asked of the mark, once nothing moves any more.
func marks(t *testing.T, w *world, want ...string) {
	t.Helper()
	synctest.Wait()
	if !slices.Equal(w.mark.asked, want) {
		t.Fatalf("asked %v, want %v", w.mark.asked, want)
	}
}

// later is the window's asking, once the mark may be tried again.
func later(t *testing.T, s *Service, w *world) {
	t.Helper()
	w.now = w.now.Add(roomRetry)
	answer(t)(s.StartRestore(t.Context(), StartRestoreCommand{}))
	synctest.Wait()
}

// waited checks how long the service waited for the disk since began.
func waited(t *testing.T, began time.Time, want time.Duration) {
	t.Helper()
	if got := time.Since(began); got != want {
		t.Fatalf("waited %v, want %v", got, want)
	}
}

// A disk that hangs under the mark holds the withdrawal back for one limit, from
// the announcement to the answer, which is that of a mark that was not written.
// Whatever the write comes to afterwards, the mark then says what is held.
func TestAHangingMarkDoesNotHoldTheWithdrawalBack(t *testing.T) {
	for name, row := range map[string]struct {
		fails error
		asked []string
	}{
		"written late": {nil, []string{"write"}},
		"failed late":  {errPort, []string{"write", "write"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, w := open(t, verified(t))
				w.served, w.save, w.mark.write = true, errPort, row.fails
				release := w.mark.hangs("write")
				began := time.Now()
				answer(t)(bind(s, removal).Announce(ByOwner(t.Context()), AnnounceCommand{}))
				waited(t, began, markLimit)
				got := owned(t, s, removal)
				outcome(t, got, Refused, codeNotSavedHeldHere)
				waited(t, began, markLimit)
				if !got.Withheld || w.served {
					t.Fatal(got.Withheld, w.served)
				}
				marks(t, w, "write")
				if !w.mark.held.None() {
					t.Fatal("the mark is written")
				}
				release()
				synctest.Wait()
				if w.mark.held.None() != (row.fails != nil) {
					t.Fatal(w.mark.held)
				}
				w.mark.write = nil
				later(t, s, w)
				marks(t, w, row.asked...)
				withheld(t, s, w, true)
				withheld(t, relaunch(t, w), w, true)
			})
		})
	}
}

// A change that is saved while the write of its mark hangs is an ordinary
// success. The mark that arrives after it is taken off again.
func TestALateMarkOfASavedChangeGoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := open(t, verified(t))
		release := w.mark.hangs("write")
		began := time.Now()
		outcome(t, owned(t, s, removal), Done, "")
		waited(t, began, markLimit)
		marks(t, w, "write")
		release()
		synctest.Wait()
		if w.mark.held.None() {
			t.Fatal("the late write is lost")
		}
		later(t, s, w)
		marks(t, w, "write", "remove")
		withheld(t, s, w, false)
	})
}

// While the removal of an older mark hangs, the mark of a newer change is not
// written, and the answer says so. It is written after that removal, which so
// takes nothing newer away.
func TestALateRemovalTakesNoNewerMark(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := open(t, verified(t))
		outcome(t, owned(t, s, another(true)), Done, "")
		release := w.mark.hangs("remove")
		outcome(t, owned(t, s, another(false)), Done, "")
		w.save = errPort
		began := time.Now()
		outcome(t, owned(t, s, removal), Refused, codeNotSavedHeldHere)
		waited(t, began, 0)
		marks(t, w, "write", "remove")
		release()
		synctest.Wait()
		if !w.mark.held.None() {
			t.Fatal(w.mark.held)
		}
		later(t, s, w)
		marks(t, w, "write", "remove", "write")
		withheld(t, s, w, true)
		withheld(t, relaunch(t, w), w, true)
	})
}

// The owner's word for the saved settings is refused while the removal of the mark
// hangs. That removal may still succeed, so the answer says that a restart gives
// the access back, until the mark is written again.
func TestAHangingRemovalUnderTheOwnersWordIsSaid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := open(t, verified(t))
		w.save = errPort
		outcome(t, owned(t, s, removal), Refused, codeWriteFailed)
		w.save = nil
		release := w.mark.hangs("remove")
		began := time.Now()
		outcome(t, owned(t, s, keep), Refused, codeNotSavedHeldHere)
		waited(t, began, markLimit)
		withheld(t, s, w, true)
		release()
		synctest.Wait()
		if !w.mark.held.None() {
			t.Fatal(w.mark.held)
		}
		later(t, s, w)
		marks(t, w, "write", "remove", "write")
		withheld(t, s, w, true)
		withheld(t, relaunch(t, w), w, true)
	})
}

// The owner's word took the mark off, the save after it failed, and the mark is not
// written again: this engine alone holds the access, and the answer says so.
func TestAWordThatIsNotSavedAndNotMarkedAgainIsSaid(t *testing.T) {
	for name, hangs := range map[string]bool{"the disk hangs": true, "the disk refuses": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, w := open(t, verified(t))
				w.save = errPort
				outcome(t, owned(t, s, removal), Refused, codeWriteFailed)
				release := func() {}
				if hangs {
					release = w.mark.hangs("write")
				} else {
					w.mark.write = errPort
				}
				outcome(t, owned(t, s, keep), Refused, codeNotSavedHeldHere)
				// Held here alone until the mark is written again.
				synctest.Wait()
				shown, err := s.Snapshot(t.Context(), SnapshotQuery{})
				if err != nil || !shown.Withheld || w.served || !w.mark.held.None() {
					t.Fatal(shown.Withheld, w.served, w.mark.held, err)
				}
				release()
				synctest.Wait()
				w.mark.write = nil
				later(t, s, w)
				withheld(t, s, w, true)
				withheld(t, relaunch(t, w), w, true)
			})
		})
	}
}

// A mark that gives no answer at the start holds everything, and Farol starts.
// The mark itself is left as it is, and the owner's word ends the hold once the
// disk answers.
func TestAStartDoesNotWaitForAHangingMark(t *testing.T) {
	s, w := open(t, verified(t))
	w.save = errPort
	outcome(t, owned(t, s, removal), Refused, codeWriteFailed)
	for name, held := range map[string]rules.HeldAccess{"nothing held": {}, "a removal held": w.mark.held, "unknown held": {Unknown: true}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := &world{t: t, file: verified(t), mark: mark{held: held}}
				release := w.mark.hangs("read")
				began := time.Now()
				s, _ := started(t, w)
				waited(t, began, markLimit)
				answer(t)(s.Publish(t.Context(), PublishCommand{}))
				shown, err := s.Snapshot(t.Context(), SnapshotQuery{})
				if err != nil || shown.Document == nil || !shown.Withheld || w.served {
					t.Fatal(shown, w.served, err)
				}
				outcome(t, owned(t, s, keep), Refused, codeWriteFailed)
				waited(t, began, markLimit)
				release()
				later(t, s, w)
				marks(t, w)
				if !sameHeld(w.mark.held, held) || w.served {
					t.Fatal(w.mark.held, w.served)
				}
				outcome(t, owned(t, s, keep), Done, "")
				withheld(t, s, w, false)
			})
		})
	}
}

// The disk hangs under the mark and the Stop before the change ends unknown. The
// change waits for the mark once, however often it is asked for, the answer says
// that a restart may give the access back, and nothing is served. The late end of
// the write lifts nothing, and the mark then says what was taken away since too.
func TestAHangingMarkUnderAnUnknownStopIsSaidAndHeld(t *testing.T) {
	const stop = 5 * time.Second
	for name, fails := range map[string]error{"written late": nil, "failed late": errPort} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, w := open(t, verified(t))
				mine := ByOwner(t.Context())
				answer(t)(s.Publish(mine, PublishCommand{}))
				w.mark.write = fails
				release := w.mark.hangs("write")
				unmade := func(change rules.Change) {
					t.Helper()
					answer(t)(Writer{Settings: s, Rule: change}.Announce(mine, AnnounceCommand{}))
					time.Sleep(stop)
					got, err := s.Retract(mine, RetractCommand{Unknown: true})
					if err != nil || got.Code != codeUnconfirmedHeldHere {
						t.Fatal(got, err)
					}
				}
				denied := func() {
					t.Helper()
					shown, err := s.Snapshot(t.Context(), SnapshotQuery{})
					if err != nil || !shown.Withheld || w.served {
						t.Fatal(shown.Withheld, w.served, err)
					}
				}
				began := time.Now()
				unmade(removal.Rule)
				waited(t, began, markLimit+stop)
				denied()
				// A newer change finds the write under way and does not wait at all.
				unmade(filePolicy(authority.LegacyProtectedFiles).Rule)
				waited(t, began, markLimit+2*stop)
				marks(t, w, "write")
				if !w.mark.held.None() {
					t.Fatal("the mark is written")
				}
				release()
				synctest.Wait()
				denied()
				w.mark.write = nil
				later(t, s, w)
				marks(t, w, "write", "write")
				if len(w.mark.held.Reductions) != 2 {
					t.Fatal(w.mark.held)
				}
				withheld(t, s, w, true)
				withheld(t, relaunch(t, w), w, true)
			})
		})
	}
}

// A write that ended while the Stop was under way holds the access past a restart:
// nothing is written again and the answer does not say otherwise.
func TestAMarkWrittenDuringTheStopIsNoWarning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := open(t, verified(t))
		mine := ByOwner(t.Context())
		answer(t)(s.Publish(mine, PublishCommand{}))
		release := w.mark.hangs("write")
		answer(t)(bind(s, removal).Announce(mine, AnnounceCommand{}))
		release()
		synctest.Wait()
		if got, err := s.Retract(mine, RetractCommand{Unknown: true}); err != nil || got.Code != "" {
			t.Fatal(got, err)
		}
		marks(t, w, "write")
		withheld(t, s, w, true)
		withheld(t, relaunch(t, w), w, true)
	})
}

// What a late reading finds stays in the mark that the next change writes.
func TestALateReadingIsNotWrittenOver(t *testing.T) {
	s, w := open(t, verified(t))
	w.save = errPort
	outcome(t, owned(t, s, removal), Refused, codeWriteFailed)
	held := w.mark.held
	synctest.Test(t, func(t *testing.T) {
		w := &world{t: t, file: verified(t), mark: mark{held: held}}
		release := w.mark.hangs("read")
		s, _ := started(t, w)
		answer(t)(s.Publish(t.Context(), PublishCommand{}))
		release()
		synctest.Wait()
		answer(t)(bind(s, filePolicy(authority.LegacyProtectedFiles)).Announce(ByOwner(t.Context()), AnnounceCommand{}))
		marks(t, w, "write")
		if len(w.mark.held.Reductions) != 2 {
			t.Fatal(w.mark.held)
		}
	})
}
