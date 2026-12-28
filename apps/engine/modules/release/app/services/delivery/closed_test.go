package delivery

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// These are the app's serialized port observations. Native locks, process
// evidence and the actual retired task journal have separate tests.
type offlineHost struct {
	client.LocalUpdateOwner // what only a local update asks
	client.LocalBackup
	*machine
	claims, releases, checks, observed, work int
	held, lost                               bool
	bad                                      string
	onObserve                                func(int)
	onSave                                   func()
	saves, verified                          int
	// rivals counts the refused claims beside the one that is held.
	rivals int
	// enclosed is the claim that the command left with its owner.
	enclosed func()
	broken   bool
}

func (o *offlineHost) Claim(string) (repo.DeliveryOwner, error) {
	if o.held {
		o.rivals++
		return nil, errDisk
	}
	o.claims++
	if o.bad == "writer" {
		return nil, errDisk
	}
	o.held = true
	return o, nil
}
func (o *offlineHost) Current(*lease.Place) bool { return o.held && !o.lost }
func (o *offlineHost) Whole() bool               { return !o.broken }
func (o *offlineHost) Release()                  { o.releases++; o.held = false }

// Enclose and end are the profile's owner, which outlives the command.
func (o *offlineHost) Enclose(_ context.Context, release func()) error {
	if o.enclosed != nil || o.bad == "not enclosed" {
		return errDisk
	}
	o.enclosed = release
	return nil
}
func (o *offlineHost) end() {
	if release := o.enclosed; release != nil {
		o.enclosed = nil
		release()
	}
}
func (o *offlineHost) OfflineOwnership(_ context.Context, r, slot string) (updater.ClosedOwnership, error) {
	o.checks++
	held := updater.ClosedOwnership{ProfileHeld: true, PromotionHeld: true, SlotHeld: true}
	if r != root || slot != userSlot || o.bad == "lost owner" && o.checks >= 2 || o.bad == "late owner" && o.cleaned > 0 {
		return held, errDisk
	}
	switch o.bad {
	case "slot":
		held.SlotHeld = false
	case "profile":
		held.ProfileHeld = false
	case "promotion":
		held.PromotionHeld = false
	}
	return held, nil
}
func (o *offlineHost) ObserveOffline(_ context.Context, h release.HelperSelfIdentity) (updater.Closure, error) {
	o.observed++
	if !o.held || h != (release.HelperSelfIdentity{}) || o.bad == "read" {
		return updater.Closure{}, errDisk
	}
	if o.onObserve != nil {
		o.onObserve(o.observed)
	}
	proof := updater.Closure{Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "at", LastQuitSHA256: "receipt", StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}}, Desktop: release.HelperSelfIdentity{PID: 45, ProcessStart: "previous"}, ProcessGone: true, Drained: true, MarkerAbsent: true}
	if o.bad == "no predecessor" {
		proof.Desktop = release.HelperSelfIdentity{}
	}
	if o.bad == "new marker" && o.observed == 2 {
		proof.MarkerAbsent = false
	}
	if o.bad == "new receipt" && o.observed == 2 || o.bad == "late receipt" && o.cleaned > 0 {
		proof.Receipt.LastQuitSHA256 = "other"
	}
	return proof, nil
}
func (o *offlineHost) idle(_ context.Context, r string) (*int64, error) {
	o.work++
	if r != root || !o.held || o.bad == "pending" || o.bad == "late work" && o.cleaned > 0 {
		return nil, errDisk
	}
	if o.bad == "route" && o.work == 2 {
		expires := int64(234)
		return &expires, nil
	}
	return nil, nil
}
func (o *offlineHost) LegacyTasks(context.Context) (int, int64, error) {
	if o.bad == "task" {
		return 1, 1, nil
	}
	if o.bad == "unreadable" {
		return 0, 0, errDisk
	}
	return 0, 0, nil
}
func (o *offlineHost) Gone(_ context.Context, pid int64) bool { return o.held && pid != 46 }
func (o *offlineHost) CleanUp(ctx context.Context, r string) lease.Report {
	if !o.held {
		panic("cleanup outside claim")
	}
	return o.machine.CleanUp(ctx, r)
}

func (o *offlineHost) Preserve(_ context.Context, r, slot string, b release.Build, proof updater.Closure) error {
	o.saves++
	if o.saves != 1 || !o.held || o.cleaned != 0 || r != root || slot != userSlot || b != o.update.slot || proof.Desktop.PID != 45 || !proof.Confirms(proof) {
		return errDisk
	}
	if o.onSave != nil {
		o.onSave()
	}
	if o.bad == "lost backup" {
		return errDisk
	}
	return nil
}
func (o *offlineHost) Verify(context.Context) error {
	o.verified++
	if !o.held || o.saves != 1 || o.cleaned == 0 || o.bad == "backup changed" {
		return errDisk
	}
	return nil
}

func offlineFixture(t *testing.T) (Offline, *offlineHost, SettleCommand, *updater.ClosedCommand) {
	t.Helper()
	m := newMachine()
	m.update.slot = before
	host := &offlineHost{machine: m}
	s := m.service()
	s.Folders, s.Processes, s.Packages = host, host, host
	cmd := starting(before, &Source{Digest: before.Digest, Image: delivery.Image{Slot: userSlot}})
	session := updater.RequestClosedUpdate()
	if !session.BeginPreflight() || !session.ClaimIfVacant() {
		t.Fatal("claim")
	}
	return Offline{Service: s, Owner: host, Backup: host, Work: host.idle}, host, cmd, session
}

func TestOfflineSettlementRequiresOriginalOwnersAndProof(t *testing.T) {
	for _, fault := range []string{"none", "writer", "profile", "promotion", "slot", "lost owner", "new marker", "new receipt", "no predecessor", "read", "work missing", "task", "route", "unreadable", "partial cleanup", "pending", "source", "missing baseline", "root replaced", "late receipt", "late work", "late owner", "recovery"} {
		t.Run(fault, func(t *testing.T) {
			o, h, cmd, c := offlineFixture(t)
			copy := *c
			h.bad = fault
			var early bool
			h.report = func(int) lease.Report { _, early = copy.BeginHandoff(); return h.whole() }
			switch fault {
			case "work missing":
				o.Work = nil
			case "source":
				h.update.slot = after
			case "missing baseline":
				cmd.Source = nil
			case "root replaced":
				h.onObserve = func(at int) { h.lost = at == 2 }
			case "partial cleanup":
				h.report = func(int) lease.Report { out := h.whole(); out.Kept = []lease.Kept{{Entry: "held"}}; return out }
			case "recovery":
				h.report = func(int) lease.Report { h.fails["no pending"] = errDisk; return h.whole() }
			}
			got, err := o.Settle(t.Context(), cmd, c)
			if early {
				t.Fatal("published handoff before recovery completed")
			}
			if h.held || h.claims > 1 || h.releases > 1 {
				t.Fatal("claim", h.claims, h.releases, h.held)
			}
			switch fault {
			case "none", "late receipt", "late work", "late owner", "recovery", "partial cleanup":
				if h.cleaned != 1 || h.releases != 1 {
					t.Fatal("cleanup", h.cleaned, h.releases)
				}
			default:
				if h.cleaned != 0 || len(h.update.steps) > 0 || len(h.steps) > 0 {
					t.Fatal("effect before admission", h.cleaned, h.update.steps, h.steps)
				}
			}
			if _, again := o.Settle(t.Context(), cmd, &copy); again == nil || h.claims > 1 {
				t.Fatal("reentered local route")
			}
			accepted, ok := copy.BeginHandoff()
			if fault == "none" {
				if err != nil || got == nil || got.Outcome != Idle || !ok || accepted.Desktop.PID != 45 || h.observed != 4 || h.work != 4 || h.saves != 1 || h.verified != 1 {
					t.Fatal(got, err, accepted, h.observed, h.work)
				}
			} else if err == nil || got != nil || ok {
				t.Fatal("failed settlement admitted handoff", got, err, ok)
			}
		})
	}
}

type historicalRecords struct{ *handoffRecords }

func (r historicalRecords) Receipt(string) (*settled.Receipt, []byte, error) {
	if r.receipt == nil {
		return nil, nil, nil
	}
	return r.receipt, []byte("historical"), nil
}

func TestOfflineRefusesEarlierProcessBeforeCleanup(t *testing.T) {
	for _, fault := range []string{"producer", "producer missing", "ready", "before pid", "after reboot", "journal", "restore", "restore unnamed", "receipt behind ready", "replaced", "changed during probe"} {
		t.Run(fault, func(t *testing.T) {
			o, h, cmd, c := offlineFixture(t)
			old := &release.Helper{PID: 46, ProcessStart: "earlier"}
			r := &handoffRecords{settling: &h.update, valid: true}
			o.Service.Updates = historicalRecords{r}
			r.ready = &settled.Kept{Handle: "/handle", Manifest: []byte(readyManifest), Operation: &restart, Helper: &release.Helper{PID: 47}, Named: true}
			r.record = settled.Record{Digest: "original", Written: 1}
			r.entries = []string{settled.Binding, settled.Copy}
			switch fault {
			case "producer", "producer missing":
				h.alive = true
				h.pending = &delivery.Intent{BuildID: "new", Written: 1, Folder: &delivery.Folder{Producer: delivery.Producer{PID: 46, Start: "earlier"}}}
				if fault == "producer missing" {
					h.pending.Folder = nil
				}
			case "ready":
				r.ready.Helper = old
				r.restore = &settled.Restore{Digest: "restore", Operation: restart, Helper: &release.Helper{PID: 47}}
			case "before pid", "after reboot", "journal":
				r.ready.Helper = nil
				if fault != "before pid" {
					r.booted = 660001
				}
				if fault == "journal" {
					r.journal = &release.Journal{Operation: restart, Phase: "verified"}
				}
			case "restore":
				r.restore = &settled.Restore{Digest: "restore", Operation: restart, Helper: old}
			case "restore unnamed":
				r.restore = &settled.Restore{Digest: "restore", Operation: restart}
			case "receipt behind ready":
				r.receipt = &settled.Receipt{Kept: settled.Kept{Operation: &restart, Helper: old}}
			case "replaced":
				h.onObserve = func(at int) {
					if at == 2 {
						r.record.Digest = "replacement"
					}
				}
			case "changed during probe":
				h.onObserve = func(at int) {
					if at == 2 {
						r.ready.Helper = old
						r.record.Digest = "new child"
					}
				}
			}
			got, err := o.Settle(t.Context(), cmd, c)
			if fault == "after reboot" {
				if err != nil || got == nil || got.Outcome != Offered || h.cleaned == 0 {
					t.Fatal(got, err, h.cleaned)
				}
				return
			}
			if err == nil || got != nil || h.cleaned != 0 || len(r.steps) > 0 || len(h.steps) > 0 {
				t.Fatal("acted on previous process", got, err, h.cleaned, r.steps, h.steps)
			}
			if _, ok := c.BeginHandoff(); ok {
				t.Fatal("handoff")
			}
		})
	}
}

type offlineClock int64

func (c offlineClock) Milliseconds() (int64, bool) { return int64(c), true }

func TestOfflineTaskChecksAtRecoveryBoundary(t *testing.T) {
	const lifetime = 12 * 60 * 60 * 1000
	for _, tc := range []struct {
		name   string
		expire int64
		want   bool
	}{
		{"expired route skips unreadable journal", 1000, true},
		{"recent route cannot ignore unreadable journal", 1001, false},
		{"pending during final measurement", 1000, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, h, cmd, c := offlineFixture(t)
			o.Service.Clock = offlineClock(lifetime + 1000)
			h.bad = "unreadable"
			h.update.measured = func(n int) {
				if tc.name == "pending during final measurement" && n == 2 {
					h.bad = "pending"
				}
			}
			o.Work = func(ctx context.Context, r string) (*int64, error) {
				_, err := h.idle(ctx, r)
				return &tc.expire, err
			}
			got, err := o.Settle(t.Context(), cmd, c)
			if tc.want != (err == nil) || tc.want != (got != nil) || tc.want != (h.cleaned == 1) {
				t.Fatal(got, err, h.cleaned)
			}
		})
	}
}

type changingHistory struct {
	*settling
	receiptReads int
	at           string
	changed      bool
}

func (r *changingHistory) replace(at string) {
	if r.at != at {
		return
	}
	r.changed = true
	r.ready = &settled.Kept{Handle: "/handle", Manifest: []byte(readyManifest), Preparation: &restart}
	r.record = settled.Record{Digest: "another preparation", Written: 2}
}

func (r *changingHistory) Receipt(string) (*settled.Receipt, []byte, error) {
	r.receiptReads++
	if r.receiptReads == 2 {
		r.replace("receipt")
	}
	return nil, nil, nil
}

func (r *changingHistory) Marker(string) (*settled.Marker, error) {
	r.replace("marker")
	if r.at == "unfence" || r.at == "withdraw" {
		return &settled.Marker{Formed: true, Handle: root + "/held"}, nil
	}
	return nil, nil
}

func TestOfflineBindsRecoveryToPreviousOwners(t *testing.T) {
	for _, fault := range []string{"receipt", "marker", "cleanup"} {
		t.Run(fault, func(t *testing.T) {
			o, h, cmd, c := offlineFixture(t)
			r := &changingHistory{settling: &h.update, at: fault}
			o.Service.Updates = r
			h.report = func(int) lease.Report { r.replace("cleanup"); return h.whole() }
			got, err := o.Settle(t.Context(), cmd, c)
			wantCleanup := 0
			if fault == "cleanup" {
				wantCleanup = 1
			}
			if _, ok := c.BeginHandoff(); !r.changed || err == nil || got != nil || ok || h.cleaned != wantCleanup || r.ready == nil || r.ready.Preparation == nil || len(r.steps) != 0 || len(h.steps) != 0 {
				t.Fatal("recovered replacement", got != nil, err, ok, h.cleaned, r.steps, h.steps)
			}
		})
	}
}

func TestOfflineRequiresCompleteCleanupBeforeRetiringAnOffer(t *testing.T) {
	for _, partial := range []bool{false, true} {
		o, h, cmd, c := offlineFixture(t)
		later := release.Build{Digest: "l", Version: "0.5.36", BuildID: "later"}
		h.update.slot = later
		cmd = starting(later, &Source{Digest: later.Digest, Image: delivery.Image{Slot: userSlot}})
		cmd.Running.BuildVersion = "91"
		h.update.ready = &settled.Kept{Handle: "/handle", Manifest: []byte(readyManifest)}
		h.update.record = settled.Record{Digest: "offer", Written: 1}
		if partial {
			h.report = func(int) lease.Report { out := h.whole(); out.Kept = []lease.Kept{{Entry: "held"}}; return out }
		}
		got, err := o.Settle(t.Context(), cmd, c)
		_, ok := c.BeginHandoff()
		if partial {
			if h.cleaned != 1 || err == nil || ok || got != nil || h.update.ready == nil || len(h.steps) != 0 || len(h.update.steps) != 0 {
				t.Fatal("retired an offer during incomplete cleanup", got, err, ok, h.cleaned, h.steps, h.update.steps)
			}
		} else {
			if err != nil || !ok || got == nil || got.Outcome != Idle || h.update.ready != nil {
				t.Fatal(got, err, ok, h.steps, h.update.steps)
			}
			h.update.wrote(t, "drop ready")
			h.took(t, "give up "+root+" /handle")
		}
	}
}

func (r *changingHistory) DropMarker(string, settled.Marker, lease.Place) error {
	r.record.Written = 2
	r.replace("unfence")
	return r.step("unfence")
}

// The marker needs two passes. The second may accept the first pass's
// new offer and write time, but never a replacement after DropMarker.
func TestOfflineMarkerBindsSecondPassToWithdrawal(t *testing.T) {
	for _, fault := range []string{"withdraw", "unfence"} {
		t.Run(fault, func(t *testing.T) {
			o, h, cmd, c := offlineFixture(t)
			r := &changingHistory{settling: &h.update, at: fault}
			r.ready = &settled.Kept{Handle: "/handle", Manifest: []byte(readyManifest), Preparation: &restart}
			r.record = settled.Record{Digest: "before", Written: 1}
			o.Service.Updates = r
			got, err := o.Settle(t.Context(), cmd, c)
			_, ok := c.BeginHandoff()
			r.wrote(t, "drop copy", "ready", "unfence")
			if fault == "unfence" {
				if !r.changed || got != nil || err == nil || ok || r.ready.Preparation == nil || len(h.steps) > 0 {
					t.Fatal("accepted a replacement after marker removal", err, ok, h.steps)
				}
			} else if err != nil || !ok || got == nil || got.Outcome != Offered || got.Record != "ready" {
				t.Fatal(err, ok, h.steps)
			}
		})
	}
}

// markedOffer needs two passes for its marker. A download may begin as the
// marker goes.
type markedOffer struct {
	*settling
	begins func()
}

func (markedOffer) Marker(string) (*settled.Marker, error) {
	return &settled.Marker{Formed: true, Handle: root + "/held"}, nil
}
func (r markedOffer) DropMarker(string, settled.Marker, lease.Place) error {
	if r.begins != nil {
		r.begins()
	}
	return r.step("unfence")
}

// The first pass may end a download that was to replace the offer, so the second
// one expects no record of it. It accepts no other one instead.
func TestOfflineMarkerFollowsAnEndedReplacement(t *testing.T) {
	const offered = "0f0e0d0c-0b0a-4908-8706-050403020100"
	for _, another := range []bool{false, true} {
		o, h, cmd, c := offlineFixture(t)
		h.pending = abandoned().pending
		h.pending.BuildID, h.pending.Folder.Producer.Start = "replacement", "s"
		h.folders[folderName] = repo.DeliveryFound{Identity: made, Private: true}
		h.folders[delivery.FolderPrefix+offered] = repo.DeliveryFound{Identity: made, Private: true}
		h.ready = &delivery.Ready{}
		h.update.ready = &settled.Kept{ID: offered, Handle: root + "/" + delivery.FolderPrefix + offered + "/github-updates/farol.zip", Manifest: []byte(readyManifest)}
		h.update.record = settled.Record{Digest: "offer", Written: 1}
		r := markedOffer{settling: &h.update}
		if another {
			r.begins = func() {
				h.pending = &delivery.Intent{BuildID: "another", Written: 9, Folder: &delivery.Folder{ID: offered, Producer: delivery.Producer{PID: 9, Start: "s"}}}
			}
		}
		o.Service.Updates = r
		got, err := o.Settle(t.Context(), cmd, c)
		_, ok := c.BeginHandoff()
		r.wrote(t, "unfence")
		steps := []string{"retire", "interrupted", "settle"}
		if !another {
			// The offer that stays is verified again.
			steps = append(steps, "select", "open /"+delivery.FolderPrefix+offered, "remove package")
		}
		h.took(t, steps...)
		if another {
			if err == nil || got != nil || ok || h.pending == nil || h.pending.BuildID != "another" {
				t.Fatal("accepted a download that began between the passes", got, err, ok)
			}
		} else if err != nil || got == nil || got.Outcome != Offered || got.Record != "offer" || !ok || h.pending != nil {
			t.Fatalf("%+v %v %v", got, err, ok)
		}
	}
}

type changingRestore struct {
	*changingHistory
	back    *settled.Restore
	changed bool
}

func (r *changingRestore) Restore(string) (*settled.Restore, error) { return r.back, nil }
func (r *changingRestore) DropRestore(string, string, repo.DeliveryOwner) error {
	r.back = nil
	return r.step("drop restore")
}
func (r *changingRestore) Journal(string, release.Operation) (*release.Journal, error) {
	r.back = &settled.Restore{Digest: "replacement", Operation: restart, Helper: &release.Helper{PID: 46, ProcessStart: "alive"}}
	r.changed = true
	return &release.Journal{Operation: restart, Phase: "prepared"}, nil
}

func TestOfflineKeepsRestoreChangedDuringJournal(t *testing.T) {
	o, h, cmd, c := offlineFixture(t)
	r := &changingRestore{changingHistory: &changingHistory{settling: &h.update, at: "withdraw"}, back: &settled.Restore{Digest: "restore", Operation: restart, NotStartedAt: &before, Prior: "prepared"}}
	r.ready = &settled.Kept{Handle: "/handle", Manifest: []byte(readyManifest), Operation: &restart, Helper: &release.Helper{PID: 47}, Named: true}
	r.record = settled.Record{Digest: "operation", Written: 1}
	o.Service.Updates = r
	got, err := o.Settle(t.Context(), cmd, c)
	if _, ok := c.BeginHandoff(); !r.changed || got != nil || err == nil || ok || r.back == nil || r.back.Helper == nil || r.back.Helper.PID != 46 || len(r.steps) != 0 {
		t.Fatal("lost replacement restore", err, ok, r.changed, r.steps)
	}
}

type changingArchive struct{ *offlineHost }

func (a changingArchive) GiveUp(context.Context, string, string, download.Archive) error {
	a.update.record.Digest = "replacement"
	return nil
}

func TestOfflineRetainsReadyChangedDuringReclaim(t *testing.T) {
	o, h, _, c := offlineFixture(t)
	later := release.Build{Digest: "l", Version: "0.5.36", BuildID: "later"}
	h.update.slot = later
	cmd := starting(later, &Source{Digest: later.Digest, Image: delivery.Image{Slot: userSlot}})
	cmd.Running.BuildVersion = "91"
	h.update.ready = &settled.Kept{Handle: "/handle", Manifest: []byte(readyManifest)}
	h.update.record = settled.Record{Digest: "offer", Written: 1}
	o.Service.Archives = changingArchive{h}
	got, err := o.Settle(t.Context(), cmd, c)
	if _, ok := c.BeginHandoff(); got != nil || err == nil || ok || h.update.ready == nil || h.update.record.Digest != "replacement" || len(h.update.steps) != 0 {
		t.Fatal(err, ok, h.update.record, h.update.steps)
	}
}

func TestOfflinePreservesBeforeRecoveryAndOnlyOnce(t *testing.T) {
	for _, fault := range []string{"missing backup", "lost backup", "new work", "new record", "lost claim", "backup changed", "previous owner alive", "stale receipt"} {
		t.Run(fault, func(t *testing.T) {
			o, h, cmd, c := offlineFixture(t)
			copy := *c
			h.bad = fault
			wantSave, wantCleanup := 1, 0
			switch fault {
			case "missing backup":
				o.Backup = nil
				wantSave = 0
			case "previous owner alive":
				h.update.ready = &settled.Kept{Handle: "/handle", Manifest: []byte(readyManifest), Operation: &restart, Helper: &release.Helper{PID: 46}}
				h.update.record = settled.Record{Digest: "before", Written: 1}
				wantSave = 0
			case "new work":
				h.onSave = func() { h.bad = "pending" }
			case "new record":
				h.onSave = func() {
					h.update.ready = &settled.Kept{Handle: "/handle", Manifest: []byte(readyManifest), Preparation: &restart}
					h.update.record = settled.Record{Digest: "changed", Written: 2}
				}
			case "stale receipt":
				h.onSave = func() {
					h.onObserve = func(at int) {
						if at == 3 {
							h.bad = "no predecessor"
						}
					}
				}
			case "lost claim":
				h.onSave = func() { h.lost = true }
			case "backup changed":
				wantCleanup = 1
			}
			if got, err := o.Settle(t.Context(), cmd, c); got != nil || err == nil {
				t.Fatal(got, err)
			}
			if _, ok := copy.BeginHandoff(); ok {
				t.Fatal("admitted failed backup")
			}
			if _, err := o.Settle(t.Context(), cmd, &copy); err == nil {
				t.Fatal("retried")
			}
			if h.saves != wantSave || h.cleaned != wantCleanup || h.held || len(h.update.steps) > 0 || len(h.steps) > 0 {
				t.Fatal(h.saves, h.cleaned, h.held, h.update.steps, h.steps)
			}
		})
	}
}
