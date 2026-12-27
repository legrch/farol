package delivery

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// These are the app's serialized port observations. Native locks, process
// evidence and the actual retired task journal have separate tests.
type offlineHost struct {
	*machine
	claims, releases, checks, observed, work int
	held, lost                               bool
	bad                                      string
	onObserve                                func(int)
}

func (o *offlineHost) Claim(string) (repo.DeliveryOwner, error) {
	o.claims++
	if o.held || o.bad == "writer" {
		return nil, errDisk
	}
	o.held = true
	return o, nil
}
func (o *offlineHost) Current(*lease.Place) bool { return o.held && !o.lost }
func (o *offlineHost) Release()                  { o.releases++; o.held = false }
func (o *offlineHost) OfflineOwnership(_ context.Context, r, slot string) (updater.ClosedOwnership, error) {
	o.checks++
	held := updater.ClosedOwnership{ProfileHeld: true, PromotionHeld: true, SlotHeld: true, Engine: updater.EngineAbsent}
	if r != root || slot != userSlot || o.bad == "lost owner" && o.checks >= 2 || o.bad == "late owner" && o.checks >= 3 {
		return held, errDisk
	}
	switch o.bad {
	case "live engine":
		held.Engine = updater.EngineRunning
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
	if o.bad == "new receipt" && o.observed == 2 || o.bad == "late receipt" && o.observed == 3 {
		proof.Receipt.LastQuitSHA256 = "other"
	}
	return proof, nil
}
func (o *offlineHost) idle(_ context.Context, r string) (*int64, error) {
	o.work++
	if r != root || !o.held || o.bad == "pending" || o.bad == "late work" && o.work >= 3 {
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

func offlineFixture(t *testing.T) (Offline, *offlineHost, SettleCommand, *updater.ClosedCommand) {
	t.Helper()
	m := newMachine()
	m.update.slot = before
	host := &offlineHost{machine: m}
	s := m.service()
	s.Folders, s.Processes, s.Packages = host, host, host
	cmd := starting(before, &Source{Digest: before.Digest, Image: delivery.Image{Slot: userSlot}})
	session := updater.RequestClosedUpdate()
	if session.Route(updater.EngineAbsent) != updater.ClaimProfile {
		t.Fatal("route")
	}
	return Offline{Service: s, Owner: host, Work: host.idle}, host, cmd, session
}

func TestOfflineSettlementRequiresOriginalOwnersAndProof(t *testing.T) {
	for _, fault := range []string{"none", "writer", "profile", "promotion", "slot", "live engine", "lost owner", "new marker", "new receipt", "no predecessor", "read", "work missing", "task", "route", "unreadable", "partial cleanup", "pending", "source", "missing baseline", "root replaced", "late receipt", "late work", "late owner", "recovery"} {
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
				if err != nil || got == nil || got.Outcome != Idle || !ok || accepted.Desktop.PID != 45 || h.observed != 3 || h.work != 3 {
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
				r.restore = &settled.Restore{Operation: restart, Helper: &release.Helper{PID: 47}}
			case "before pid", "after reboot", "journal":
				r.ready.Helper = nil
				if fault != "before pid" {
					r.booted = 660001
				}
				if fault == "journal" {
					r.journal = &release.Journal{Operation: restart, Phase: "verified"}
				}
			case "restore":
				r.restore = &settled.Restore{Operation: restart, Helper: old}
			case "restore unnamed":
				r.restore = &settled.Restore{Operation: restart}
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
