package settings

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const otherID = "00000000-0000-4000-8000-000000000003"

var (
	removal = ChangeCommand{Rule: rules.Ruled(func(s rules.State) (rules.Delta, error) { return rules.Remove(s, folderID) })}
	rename  = ChangeCommand{Rule: rules.Ruled(func(s rules.State) (rules.Delta, error) { return rules.Rename(s, "Desk") })}
	keep    = ChangeCommand{Rule: func(d *document.Object) (*document.Object, error) { return d, nil }, SkipUnchanged: true, Keep: true}
)

// another adds a second folder, or removes it again.
func another(there bool) ChangeCommand {
	return ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) {
		folders := slices.DeleteFunc(d.List("computer.workspaces"), func(member any) bool {
			folder, _ := member.(*document.Object)
			return folder.Text("workspaceId") == otherID
		})
		if there {
			folder, _ := document.Decode([]byte(`{"workspaceId":"` + otherID + `","root":"/b","label":"B","access":"read","excludedPaths":[],"rootIdentity":{"device":"1","inode":"3"}}`))
			folders = append(folders, folder)
		}
		return d.With("revision", d.Count("revision")+1).With("computer.workspaces", folders), nil
	}}
}

// relaunch is the next start of Farol over the same disk, with nothing said to
// it by the desktop. It publishes what it may.
func relaunch(t *testing.T, w *world) *Service {
	t.Helper()
	next := &world{t: t, file: w.file, served: true, mark: mark{held: w.mark.held}}
	s, _ := started(t, next)
	if _, err := s.Publish(t.Context(), PublishCommand{}); err != nil {
		t.Fatal(err)
	}
	*w = world{t: t, file: next.file, served: next.served, published: next.published, mark: next.mark}
	s, _ = started(t, w)
	answer(t)(s.Publish(t.Context(), PublishCommand{}))
	w.asked, w.mark.asked = nil, nil
	return s
}

// withheld checks what a state shows, what is served and whether a mark is there.
func withheld(t *testing.T, s *Service, w *world, want bool) {
	t.Helper()
	shown, err := s.Snapshot(t.Context(), SnapshotQuery{})
	if err != nil || shown.Withheld != want || w.served == want || w.mark.held.None() == want {
		t.Fatal(shown.Withheld, w.served, w.mark.held, err)
	}
}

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

// A save that was sent and left the old file ends no hold, whatever the
// withdrawal before it came to.
func TestASentSaveThatLeftTheOldFileKeepsTheHold(t *testing.T) {
	for name, row := range map[string]struct {
		withdraw error
		asked    context.Context
	}{
		"a Stop refused the withdrawal": {errStop, context.WithValue(t.Context(), capability.NothingStopped{}, true)},
		"the withdrawal failed":         {errPort, t.Context()},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			w.withdraw, w.submit, w.stays = row.withdraw, errPort, true
			got, err := s.Change(ByOwner(row.asked), removal)
			if err != nil {
				t.Fatal(err)
			}
			outcome(t, got.Outcome, Unknown, codeWriteFailed)
			withheld(t, s, w, true)
			withheld(t, relaunch(t, w), w, true)
		})
	}
}

// routed is a chosen Codex under a Task route the owner approved.
func routed(t *testing.T) *document.Object {
	t.Helper()
	return chosenCodex(t).With("nativeHosts.taskRoute", route(t, "1"))
}

// A host check that is not saved withdraws the Task route in memory alone. The
// file still has it, so what the owner took away with it stays held.
func TestATaskRouteThatTheFileStillHasIsHeld(t *testing.T) {
	elsewhere := ChangeCommand{Edit: codexAt("/y/codex"), Host: true}
	for name, row := range map[string]struct {
		fail   func(*Service, *world)
		take   ChangeCommand
		record *ChangeCommand
	}{
		"another Codex file":             {func(_ *Service, w *world) { w.save = errPort }, elsewhere, nil},
		"a writer lost during the write": {func(s *Service, w *world) { w.on = map[string]func(){"withdraw": s.lose} }, elsewhere, nil},
		"the route off and a failed check": {func(_ *Service, w *world) { w.save = errPort }, ChangeCommand{Edit: rules.ClearRoute},
			&ChangeCommand{Edit: rules.HostFailed("unreachable", ""), Host: true}},
		"the route off over a writer lost after a failed check": {func(s *Service, w *world) {
			w.save = errPort
			if change(t, s, ChangeCommand{Edit: rules.HostFailed("unreachable", ""), Host: true}).Status == Done {
				t.Fatal("the check is saved")
			}
			s.lose()
		}, ChangeCommand{Edit: rules.ClearRoute}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, routed(t))
			w.served, w.moved = true, true
			row.fail(s, w)
			if got := owned(t, s, row.take); got.Status == Done {
				t.Fatal(got.Code)
			}
			if row.record != nil && change(t, s, *row.record).Status == Done {
				t.Fatal("the check is saved")
			}
			if w.mark.held.None() || w.served || w.file.At("nativeHosts.taskRoute") == nil {
				t.Fatal(w.mark.held, w.served, w.file.At("nativeHosts.taskRoute"))
			}
			s = relaunch(t, w)
			withheld(t, s, w, true)
			w.moved = true
			outcome(t, owned(t, s, row.take), Done, "")
			withheld(t, s, w, false)
			withheld(t, relaunch(t, w), w, false)
		})
	}
}

// provenCodex is a check of the chosen Codex that proved its handoff.
func provenCodex(t *testing.T) rules.Host {
	t.Helper()
	host := rules.Host{ExecutablePath: "/x/codex", ExecutableSHA256: hex("a"), Version: "1.2.3",
		Protocol: "codex-app-server/v2", SchemaSHA256: hex("b"), BuildID: hex("c")}
	evidence, err := document.Decode([]byte(`{
		"handoff":{"executablePath":"/x/codex","executableSha256":"` + hex("a") + `","baseSchemaSha256":"` + hex("b") + `","status":"supported",
			"contract":{"version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + hex("d") + `","projectBoundCreateStatus":true}},
		"followup":{"executablePath":"/x/codex","executableSha256":"` + hex("a") + `","baseSchemaSha256":"` + hex("b") + `","status":"supported",
			"contract":{"kind":"codex-followup-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"` + hex("d") + `","schemaSha256":"` + hex("e") + `"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	host.TaskSource = evidence.(*document.Object)
	return host
}

// A check of the chosen Codex writes its own findings into what the owner took
// away: the generation into the route, a new digest after an update in place. The
// file is still his choice, so the hold stands.
func TestACheckOfCodexEndsNoHold(t *testing.T) {
	supported := provenCodex(t)
	updated := supported
	updated.ExecutableSHA256, updated.TaskSource = hex("d"), nil
	for name, row := range map[string]struct {
		take  ChangeCommand
		found rules.Host
		moved string
	}{
		"the route off, its file checked":        {ChangeCommand{Edit: rules.ClearRoute}, supported, "nativeHosts.taskRoute.hostGeneration"},
		"Codex forgotten, then updated in place": {ChangeCommand{Edit: rules.ClearHost, Host: true}, updated, "nativeHosts.codex.executableSha256"},
	} {
		t.Run(name, func(t *testing.T) {
			saved := routed(t)
			s, w := open(t, saved)
			w.served, w.moved, w.save = true, true, errPort
			if got := owned(t, s, row.take); got.Status == Done || !got.Withheld {
				t.Fatal(got.Status, got.Code, got.Withheld)
			}
			w.save = nil
			got := change(t, s, ChangeCommand{Edit: rules.RecordHost(row.found, "2026-10-04T10:00:00.000Z"), Host: true})
			outcome(t, got, Done, "")
			if before, now := saved.Get(row.moved), w.file.Get(row.moved); now == nil || before == now || !got.Withheld {
				t.Fatal(before, now, got.Withheld)
			}
			withheld(t, s, w, true)
			s = relaunch(t, w)
			withheld(t, s, w, true)
			w.moved = true
			outcome(t, owned(t, s, row.take), Done, "")
			withheld(t, s, w, false)
			withheld(t, relaunch(t, w), w, false)
		})
	}
}

// Only what settles the hold ends it, here and after a relaunch alike.
func TestWhatEndsAHold(t *testing.T) {
	record := func(d *document.Object) (*document.Object, error) { return opensComputer(d) }
	for name, row := range map[string]struct {
		do    func(*testing.T, *Service)
		ended bool
	}{
		"the change again": {func(t *testing.T, s *Service) { outcome(t, owned(t, s, removal), Done, "") }, true},
		"his word":         {func(t *testing.T, s *Service) { outcome(t, owned(t, s, keep), Done, "") }, true},
		"a rename":         {func(t *testing.T, s *Service) { outcome(t, owned(t, s, rename), Done, "") }, false},
		"another folder":   {func(t *testing.T, s *Service) { outcome(t, owned(t, s, another(true)), Done, "") }, false},
		"write for it": {func(t *testing.T, s *Service) {
			outcome(t, owned(t, s, ChangeCommand{Edit: access("write")}), Done, "")
		}, false},
		"a record of Farol":    {func(t *testing.T, s *Service) { outcome(t, change(t, s, ChangeCommand{Edit: record}), Done, "") }, false},
		"his word in a record": {func(t *testing.T, s *Service) { change(t, s, keep) }, false},
		"another folder and the change again": {func(t *testing.T, s *Service) {
			outcome(t, owned(t, s, another(true)), Done, "")
			outcome(t, owned(t, s, removal), Done, "")
		}, true},
		"another folder come and gone": {func(t *testing.T, s *Service) {
			outcome(t, owned(t, s, another(true)), Done, "")
			outcome(t, owned(t, s, another(false)), Done, "")
		}, false},
	} {
		for when, relaunched := range map[string]bool{"in this engine": false, "after a relaunch": true} {
			t.Run(name+", "+when, func(t *testing.T) {
				s, w := open(t, verified(t))
				w.save = errPort
				outcome(t, owned(t, s, removal), Refused, codeWriteFailed)
				w.save = nil
				if relaunched {
					s = relaunch(t, w)
				}
				row.do(t, s)
				withheld(t, s, w, !row.ended)
				withheld(t, relaunch(t, w), w, !row.ended)
			})
		}
	}
}

// A mark that says no more than that something is held ends by his word alone.
func TestAnUnknownMarkEndsByHisWordAlone(t *testing.T) {
	w := &world{t: t, file: verified(t), mark: mark{held: rules.HeldAccess{Unknown: true}}}
	s := relaunch(t, w)
	for _, command := range []ChangeCommand{removal, another(true), rename} {
		outcome(t, owned(t, s, command), Done, "")
		withheld(t, s, w, true)
	}
	outcome(t, owned(t, s, keep), Done, "")
	withheld(t, s, w, false)
}

// His word is durable: a mark that cannot be removed says that nothing is held.
// Where not even that can be written, the word is refused and the hold stays.
func TestHisWordOutlivesAMarkThatCannotBeRemoved(t *testing.T) {
	taken := verified(t)
	s, w := open(t, taken)
	w.save = errPort
	outcome(t, owned(t, s, removal), Refused, codeWriteFailed)
	for name, held := range map[string]rules.HeldAccess{"known": w.mark.held, "unknown": {Unknown: true}} {
		t.Run(name, func(t *testing.T) {
			w := &world{t: t, file: taken, mark: mark{held: held}}
			s := relaunch(t, w)
			withheld(t, s, w, true)
			w.mark.remove, w.mark.write = errPort, errPort
			got := owned(t, s, keep)
			outcome(t, got, Refused, codeWriteFailed)
			if !got.Withheld {
				t.Fatal("the hold ended")
			}
			withheld(t, s, w, true)
			w.mark.write = nil
			outcome(t, owned(t, s, keep), Done, "")
			withheld(t, s, w, false)
			withheld(t, relaunch(t, w), w, false)
			// A word that is not saved leaves the hold in the mark.
			w = &world{t: t, file: taken, mark: mark{held: held}}
			s = relaunch(t, w)
			w.save = errPort
			outcome(t, owned(t, s, keep), Refused, codeWriteFailed)
			withheld(t, s, w, true)
			withheld(t, relaunch(t, w), w, true)
		})
	}
}

// A start over settings that hold the change already says nothing and removes the
// mark; one over settings that cannot be read keeps it.
func TestAStartComparesTheMarkWithTheFile(t *testing.T) {
	saved := verified(t)
	s, w := open(t, saved)
	w.save = errPort
	outcome(t, owned(t, s, removal), Refused, codeWriteFailed)
	held := w.mark.held
	made, err := removal.Rule(saved)
	if err != nil {
		t.Fatal(err)
	}
	w = &world{t: t, file: made, mark: mark{held: held}}
	withheld(t, relaunch(t, w), w, false)
	w = &world{t: t, file: saved, loads: 1, mark: mark{held: held}}
	s = New(Dependencies{Documents: w, Held: &w.mark, Timers: systemTimers{}, History: w, Delivery: true, NewID: func() string { return computerID }})
	if got, err := s.Initialize(t.Context(), InitializeCommand{}); err != nil || got.Status == Done || !got.Withheld || w.mark.held.None() {
		t.Fatal(got, err)
	}
}

// Settings of more exclusions than one approval holds are compared too: a removal
// that was saved before the kill leaves nothing to hold.
func TestAStartEndsTheMarkOverMoreExclusionsThanAnApprovalHolds(t *testing.T) {
	folders := []any{}
	for n, id := range []string{folderID, otherID, "00000000-0000-4000-8000-000000000004"} {
		root := "/f" + strconv.Itoa(n)
		paths := []any{}
		for at := range 17 {
			paths = append(paths, root+"/"+strconv.Itoa(at))
		}
		folders = append(folders, document.New(document.Pair{Key: "workspaceId", Value: id}, document.Pair{Key: "root", Value: root},
			document.Pair{Key: "label", Value: "F"}, document.Pair{Key: "access", Value: "read"}, document.Pair{Key: "excludedPaths", Value: paths},
			document.Pair{Key: "rootIdentity", Value: document.New(document.Pair{Key: "device", Value: "1"}, document.Pair{Key: "inode", Value: strconv.Itoa(n + 2)})}))
	}
	before := verified(t).With("setup.computer.verified", nil).With("computer.workspaces", folders)
	after := before.With("computer.workspaces", folders[1:])
	held := rules.HeldAccess{Reductions: []rules.Reduction{{Before: before, Lowered: after}}}
	w := &world{t: t, file: after, mark: mark{held: held}}
	withheld(t, relaunch(t, w), w, false)
	w = &world{t: t, file: before, mark: mark{held: held}}
	withheld(t, relaunch(t, w), w, true)
}

// A change that gives beside what it takes is compared as he asked for it: saved
// before the kill, it is held for nobody.
func TestAMixedChangeThatWasSavedIsNotHeldByItsMark(t *testing.T) {
	saved, err := excluding("/a/b")(verified(t))
	if err != nil {
		t.Fatal(err)
	}
	s, w := open(t, saved)
	var held rules.HeldAccess
	w.on = map[string]func(){"saved": func() { held = w.mark.held }}
	outcome(t, owned(t, s, ChangeCommand{Edit: excluding("/a/secrets")}), Done, "")
	w.mark.held = held
	withheld(t, relaunch(t, w), w, false)
	w.file, w.mark.held = saved, held
	withheld(t, relaunch(t, w), w, true)
}

// The mark is there before anything else happens for the change, and until it is
// saved: a kill at any point leaves it, or the saved document.
func TestTheMarkIsRaisedBeforeTheChangeAndRemovedAfterIt(t *testing.T) {
	s, w := open(t, verified(t))
	points := []string{}
	w.on = map[string]func(){}
	for _, point := range []string{"withdraw", "saved", "load"} {
		w.on[point] = func() {
			points = append(points, point)
			if w.mark.held.None() {
				t.Error("no mark at", point)
			}
		}
	}
	outcome(t, owned(t, s, removal), Done, "")
	if !slices.Equal(points, []string{"withdraw", "saved", "load"}) || !slices.Equal(w.mark.asked, []string{"write", "remove"}) {
		t.Fatal(points, w.mark.asked)
	}
	// A change that takes nothing, and a record of Farol, touch no mark.
	w.mark.asked = nil
	outcome(t, owned(t, s, another(true)), Done, "")
	outcome(t, change(t, s, another(false)), Done, "")
	w.save = errPort
	outcome(t, change(t, s, another(true)), Refused, codeWriteFailed)
	if len(w.mark.asked) != 0 {
		t.Fatal(w.mark.asked)
	}
}

// Announced, the mark is there before anything is stopped. The change that is
// then not made leaves none, and one refused before stays in it.
func TestAnAnnouncedChangeIsMarkedUntilItIsMadeOrTakenBack(t *testing.T) {
	s, w := open(t, verified(t))
	mine := ByOwner(t.Context())
	announce := func(command ChangeCommand) {
		t.Helper()
		answer(t)(s.Announce(mine, AnnounceCommand{Change: command.Rule}))
	}
	announce(rename)
	answer(t)(s.Announce(t.Context(), AnnounceCommand{Change: removal.Rule}))
	if len(w.mark.asked) != 0 {
		t.Fatal("marked", w.mark.asked)
	}
	announce(removal)
	if len(w.mark.held.Reductions) != 1 || w.order() != "" {
		t.Fatal(w.mark.held)
	}
	// The same change writes the mark no second time.
	outcome(t, owned(t, s, removal), Done, "")
	if !slices.Equal(w.mark.asked, []string{"write", "remove"}) {
		t.Fatal(w.mark.asked)
	}
	s, w = open(t, verified(t))
	announce(removal)
	answer(t)(s.Retract(mine, RetractCommand{}))
	if !w.mark.held.None() {
		t.Fatal("left by a change that was not made", w.mark.held)
	}
	// Over a lost writer nothing can be made, and the mark names the change.
	s.lose()
	announce(removal)
	answer(t)(s.Retract(mine, RetractCommand{}))
	if len(w.mark.held.Reductions) != 1 || w.mark.held.Unknown {
		t.Fatal(w.mark.held)
	}
	withheld(t, relaunch(t, w), w, true)
}

// Allowing the commands on a profile of the earlier file policy also chooses the
// policy of the approved roots. Neither takes anything away, so neither is marked.
func TestAllowingTheCommandsOnAnEarlierPolicyRaisesNoMark(t *testing.T) {
	d, err := document.Parse(verified(t).With("computer.filePolicy", "").With("computer.commands", "none"))
	if err != nil {
		t.Fatal(err)
	}
	s, w := open(t, d)
	mine := ByOwner(t.Context())
	for _, command := range []ChangeCommand{
		{Rule: rules.Ruled(func(s rules.State) (rules.Delta, error) { return rules.SetCommands(s, authority.WorkspaceCommands) })},
		{Rule: rules.Ruled(func(s rules.State) (rules.Delta, error) { return rules.SetPolicy(s, authority.RootScopedFiles) })},
	} {
		answer(t)(s.Announce(mine, AnnounceCommand{Change: command.Rule}))
		outcome(t, owned(t, s, command), Done, "")
	}
	if len(w.mark.asked) != 0 || w.file.Text("computer.filePolicy") != "approved-roots-v1" {
		t.Fatal(w.mark.asked)
	}
}

// filePolicy chooses the owner's file policy.
func filePolicy(policy authority.FilePolicy) ChangeCommand {
	return ChangeCommand{Rule: rules.Ruled(func(s rules.State) (rules.Delta, error) { return rules.SetPolicy(s, policy) })}
}

// Where nobody knows what became of the Stop before it, the announced change is
// held as one that was not saved, and what is published is withdrawn.
func TestAnAnnouncedChangeOfUnknownEndIsHeld(t *testing.T) {
	for name, lost := range map[string]bool{"a writer that goes on": false, "a lost writer": true} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			mine := ByOwner(t.Context())
			answer(t)(s.Publish(mine, PublishCommand{}))
			answer(t)(s.Announce(mine, AnnounceCommand{Change: filePolicy(authority.LegacyProtectedFiles).Rule}))
			if !w.served || w.mark.held.None() {
				t.Fatal(w.served, w.mark.held)
			}
			if lost {
				s.lose()
			}
			w.mark.asked = nil
			answer(t)(s.Retract(mine, RetractCommand{Unknown: true}))
			withheld(t, s, w, true)
			// The mark is there all the while.
			if len(w.mark.asked) != 0 {
				t.Fatal(w.mark.asked)
			}
			s = relaunch(t, w)
			withheld(t, s, w, true)
			outcome(t, owned(t, s, filePolicy(authority.LegacyProtectedFiles)), Done, "")
			withheld(t, s, w, false)
		})
	}
	// A change that only gives access is held by nothing.
	s, w := open(t, verified(t))
	mine := ByOwner(t.Context())
	answer(t)(s.Publish(mine, PublishCommand{}))
	answer(t)(s.Announce(mine, AnnounceCommand{Change: another(true).Edit}))
	answer(t)(s.Retract(mine, RetractCommand{Unknown: true}))
	withheld(t, s, w, false)
}

// Where the mark of such a change cannot be written, only this engine holds it,
// and taking it back says so. A mark that is written by then, access that may
// still be served, a refusal and a change that takes nothing away say nothing.
func TestAnAnnouncedChangeOfUnknownEndSaysWhereItIsNotMarked(t *testing.T) {
	for name, row := range map[string]struct {
		change  ChangeCommand
		later   func(*Service, *world)
		unknown bool
		code    string
	}{
		"not marked":      {removal, func(*Service, *world) {}, true, codeUnconfirmedHeldHere},
		"a lost writer":   {removal, func(s *Service, _ *world) { s.lose() }, true, codeUnconfirmedHeldHere},
		"marked by then":  {removal, func(_ *Service, w *world) { w.mark.write = nil }, true, ""},
		"may be served":   {removal, func(_ *Service, w *world) { w.withdraw, w.hold = errPort, errPort }, true, ""},
		"refused":         {removal, func(*Service, *world) {}, false, ""},
		"takes none away": {another(true), func(*Service, *world) {}, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			mine := ByOwner(t.Context())
			answer(t)(s.Publish(mine, PublishCommand{}))
			w.mark.write, w.mark.remove = errPort, errPort
			change := row.change.Rule
			if change == nil {
				change = row.change.Edit
			}
			answer(t)(s.Announce(mine, AnnounceCommand{Change: change}))
			row.later(s, w)
			got, err := s.Retract(mine, RetractCommand{Unknown: row.unknown})
			if err != nil || got.Code != row.code {
				t.Fatal(got, err)
			}
			if row.code != "" && (w.served || !w.mark.held.None()) {
				t.Fatal(w.served, w.mark.held)
			}
		})
	}
	// The writer was lost before the change was announced.
	s, w := open(t, verified(t))
	mine := ByOwner(t.Context())
	answer(t)(s.Publish(mine, PublishCommand{}))
	w.mark.write, w.mark.remove = errPort, errPort
	s.lose()
	answer(t)(s.Announce(mine, AnnounceCommand{Change: removal.Rule}))
	if got, err := s.Retract(mine, RetractCommand{Unknown: true}); err != nil || got.Code != codeUnconfirmedHeldHere || w.served {
		t.Fatal(got, w.served, err)
	}
}

// The Stop of unknown end still restricts as the change before it is taken back.
// What is published is withdrawn all the same, so that nothing is served then and
// nothing is served again once the Stop is over and the hold stays.
func TestAnAnnouncedChangeOfUnknownEndIsWithdrawnUnderTheStop(t *testing.T) {
	for name, row := range map[string]struct {
		mark error
		code string
	}{"marked": {nil, ""}, "not marked": {errPort, codeUnconfirmedHeldHere}} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			mine := ByOwner(t.Context())
			answer(t)(s.Publish(mine, PublishCommand{}))
			w.mark.write = row.mark
			answer(t)(s.Announce(mine, AnnounceCommand{Change: removal.Rule}))
			w.withdraw, w.restricted, w.asked = errStop, true, nil
			got, err := s.Retract(mine, RetractCommand{Unknown: true})
			if err != nil || got.Code != row.code {
				t.Fatal(got, err)
			}
			nothing := func() {
				t.Helper()
				shown, err := s.Snapshot(t.Context(), SnapshotQuery{})
				if err != nil || !shown.Withheld || shown.Served.Kind != peer.ServedNone || w.served {
					t.Fatal(shown.Withheld, shown.Served, w.served, err)
				}
			}
			nothing()
			if asked := w.order(); asked != "withdraw" {
				t.Fatal(asked)
			}
			w.withdraw, w.restricted = nil, false
			w.now = w.now.Add(roomRetry)
			answer(t)(s.Restore(t.Context(), RestoreCommand{}))
			nothing()
			answer(t)(s.Publish(mine, PublishCommand{}))
			nothing()
			if asked := w.order(); asked != "withdraw" {
				t.Fatal(asked)
			}
		})
	}
}

// A write that was not read back leaves the file unread, and the next change
// finds it so still. A reduction is held by the last document known, and a change
// that only gives access holds nothing.
func TestAReductionOverAFileThatCannotBeReadIsHeld(t *testing.T) {
	for name, row := range map[string]struct {
		change ChangeCommand
		mark   error
		code   string
		held   bool
	}{
		"a removal":          {removal, nil, codeReadFailed, true},
		"a removal unmarked": {removal, errPort, codeNotSavedHeldHere, true},
		"a further folder":   {another(true), nil, codeReadFailed, false},
	} {
		t.Run(name, func(t *testing.T) {
			saved := verified(t)
			s, w := open(t, saved)
			answer(t)(s.Publish(t.Context(), PublishCommand{}))
			// Neither the readback, nor the reading after it, nor the one before the
			// next change.
			w.submit, w.stays, w.loads = errPort, true, 1
			if got := change(t, s, ChangeCommand{Edit: opensComputer}); got.Status != Unknown || got.Withheld || !w.served {
				t.Fatal(got.Status, got.Code, got.Withheld, w.served)
			}
			if shown, err := s.Snapshot(t.Context(), SnapshotQuery{}); err != nil || !shown.Unread {
				t.Fatal("shown as what the file has", err)
			}
			w.submit, w.loads, w.mark.write = nil, 1, row.mark
			got := owned(t, s, row.change)
			outcome(t, got, Refused, row.code)
			if got.Withheld != row.held || w.served == row.held || w.mark.held.None() == (row.held && row.mark == nil) {
				t.Fatal(got.Withheld, w.served, w.mark.held)
			}
			if row.mark == nil {
				withheld(t, relaunch(t, w), w, row.held)
			}
		})
	}
}

// A reduction asked twice over an unread file is held once, and ends with the
// reading that shows it.
func TestAReductionThatWasSavedUnreadEndsWithTheReading(t *testing.T) {
	s, w := open(t, verified(t))
	w.submit, w.loads = errPort, 3
	outcome(t, owned(t, s, removal), Unknown, codeWriteFailed)
	outcome(t, owned(t, s, removal), Refused, codeReadFailed)
	if len(w.mark.held.Reductions) != 1 {
		t.Fatal(w.mark.held)
	}
	w.submit, w.loads = nil, 0
	answer(t)(s.Restore(t.Context(), RestoreCommand{}))
	withheld(t, s, w, false)
}

// A restore that finds the access held takes no authority: a change of the owner
// is not refused beside it.
func TestARestoreThatPublishesNothingHoldsNoAuthority(t *testing.T) {
	s, w := open(t, verified(t))
	w.save = errPort
	outcome(t, owned(t, s, removal), Refused, codeWriteFailed)
	held := false
	s.deps.Hold = func(context.Context) (func(), bool) { held = true; return func() {}, true }
	got, err := s.Restore(t.Context(), RestoreCommand{})
	if err != nil || got.Status != Done || !got.Owed || held {
		t.Fatal(got, held, err)
	}
	withheld(t, s, w, true)
}

// Without a mark the access is withdrawn and the save is tried all the same. A
// saved change is a success; any other says that only this engine withholds.
func TestAMarkThatCannotBeWrittenIsSaidUnlessTheChangeIsSaved(t *testing.T) {
	for name, row := range map[string]struct {
		fail   func(*Service, *world)
		status Status
		code   string
	}{
		"saved":     {func(*Service, *world) {}, Done, ""},
		"not saved": {func(_ *Service, w *world) { w.save = errPort }, Refused, codeNotSavedHeldHere},
		"unknown":   {func(_ *Service, w *world) { w.submit, w.loads = errPort, 2 }, Unknown, codeUnconfirmedHeldHere},
		"lost":      {func(s *Service, _ *world) { s.lose() }, Refused, codeNotSavedHeldHere},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			w.served, w.mark.write, w.mark.remove = true, errPort, errPort
			row.fail(s, w)
			got := owned(t, s, removal)
			outcome(t, got, row.status, row.code)
			if got.Withheld != (row.status != Done) {
				t.Fatal("withheld", got.Withheld)
			}
			// A change that takes nothing keeps its own answer.
			w.save = errPort
			if other := owned(t, s, rename); other.Status == Done || other.Code == codeNotSavedHeldHere && name != "lost" {
				t.Fatal(other.Status, other.Code)
			}
		})
	}
}

// Where the withdrawal and the engine's own hold both fail, the access may still
// be served: no answer says that it is not, also where the mark failed too.
func TestAnAnswerDoesNotSayThatServedAccessIsHeld(t *testing.T) {
	for name, row := range map[string]struct {
		fail   func(*Service, *world)
		status Status
	}{
		"during the change": {func(*Service, *world) {}, Unknown},
		"by a lost writer":  {func(s *Service, _ *world) { answer(t)(s.Cut(t.Context(), CutCommand{})) }, Refused},
	} {
		for hold, failed := range map[string]error{"held": nil, "served": errPort} {
			t.Run(name+", "+hold, func(t *testing.T) {
				s, w := open(t, verified(t))
				w.withdraw, w.hold, w.save, w.mark.write, w.mark.remove = errPort, failed, errPort, errPort, errPort
				row.fail(s, w)
				got := owned(t, s, removal)
				said := got.Code == codeNotSavedHeldHere || got.Code == codeUnconfirmedHeldHere
				if got.Status == Done || said != (failed == nil) || failed != nil && got.Status != row.status {
					t.Fatal(got.Status, got.Code)
				}
			})
		}
	}
}

// What the disk did not take is written once it does, beside the window's asking
// and not at once, whether it is the mark or its removal.
func TestTheMarkIsBroughtToWhatItIsToSayLater(t *testing.T) {
	asked := func(t *testing.T, s *Service) {
		t.Helper()
		answer(t)(s.StartRestore(t.Context(), StartRestoreCommand{}))
		s.mu.lock()
		over := s.restoring
		s.mu.unlock()
		if over != nil {
			ends(t, "the restore", over)
		}
	}
	s, w := open(t, verified(t))
	w.save, w.mark.write = errPort, errPort
	outcome(t, owned(t, s, removal), Refused, codeNotSavedHeldHere)
	// The restore that the refused write left owed tries it once more.
	asked(t, s)
	w.save, w.mark.write, w.mark.asked = nil, nil, nil
	asked(t, s)
	if len(w.mark.asked) != 0 {
		t.Fatal("asked at once")
	}
	w.now = w.now.Add(roomRetry)
	asked(t, s)
	withheld(t, s, w, true)
	withheld(t, relaunch(t, w), w, true)

	s, w = open(t, verified(t))
	w.on = map[string]func(){"saved": func() { w.mark.write, w.mark.remove = errPort, errPort }}
	outcome(t, owned(t, s, removal), Done, "")
	if w.mark.held.None() || !w.served {
		t.Fatal(w.mark.held, w.served)
	}
	w.mark.write, w.mark.remove = nil, nil
	w.now = w.now.Add(roomRetry)
	asked(t, s)
	withheld(t, s, w, false)
}

// A mark names what was taken, and not the settings it was taken from: one that
// stayed on the disk holds nothing against what the owner gave since.
func TestAMarkThatStayedHoldsNothingThatWasGivenSince(t *testing.T) {
	saved := verified(t)
	s, w := open(t, saved)
	w.save = errPort
	outcome(t, owned(t, s, removal), Refused, codeWriteFailed)
	held := w.mark.held
	made, err := removal.Rule(saved)
	if err != nil {
		t.Fatal(err)
	}
	since, err := another(true).Edit(made)
	if err != nil {
		t.Fatal(err)
	}
	w = &world{t: t, file: since, mark: mark{held: held}}
	withheld(t, relaunch(t, w), w, false)
	// The folder that was taken away is held beside the new one.
	both, err := another(true).Edit(saved)
	if err != nil {
		t.Fatal(err)
	}
	w = &world{t: t, file: both, mark: mark{held: held}}
	withheld(t, relaunch(t, w), w, true)
}

// Each reduction is held by itself, and one that is made again ends alone.
func TestTwoReductionsAreHeldEachByItself(t *testing.T) {
	d, err := another(true).Edit(verified(t))
	if err != nil {
		t.Fatal(err)
	}
	s, w := open(t, d)
	readOnly := ChangeCommand{Rule: rules.Ruled(func(s rules.State) (rules.Delta, error) { return rules.SetCommands(s, authority.NoCommands) })}
	w.save = errPort
	outcome(t, owned(t, s, removal), Refused, codeWriteFailed)
	outcome(t, owned(t, s, readOnly), Refused, codeWriteFailed)
	outcome(t, owned(t, s, removal), Refused, codeWriteFailed)
	if len(w.mark.held.Reductions) != 2 {
		t.Fatal(len(w.mark.held.Reductions))
	}
	w.save = nil
	s = relaunch(t, w)
	outcome(t, owned(t, s, removal), Done, "")
	withheld(t, s, w, true)
	outcome(t, owned(t, s, readOnly), Done, "")
	withheld(t, s, w, false)
}

// A writer without a mark withholds by itself and says so.
func TestAWriterWithoutAMarkSaysSo(t *testing.T) {
	s, w := open(t, verified(t))
	s.deps.Held = nil
	w.save = errPort
	outcome(t, owned(t, s, removal), Refused, codeNotSavedHeldHere)
	if w.served {
		t.Fatal("served")
	}
}
