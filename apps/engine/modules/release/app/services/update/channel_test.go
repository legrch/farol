package update

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// summary is the part of the view that says what became of an effect.
func summary(view rules.View) string {
	words := []string{string(view.Phase), view.Code, view.BlockedBy}
	if view.RecoveryRequired {
		words = append(words, "recovery")
	}
	if view.Noticed && view.Notice.BlockedBy != "" {
		words = append(words, "notice="+view.Notice.BlockedBy)
	}
	if view.Automatic.Code != "" {
		words = append(words, "automatic="+view.Automatic.Code)
	}
	if view.OnQuit.Code != "" {
		words = append(words, "quit="+view.OnQuit.Code)
	}
	return strings.Join(strings.Fields(strings.Join(words, " ")), " ")
}

func (f *fixture) lose() {
	f.t.Helper()
	if _, err := f.service.Lose(context.Background(), LoseCommand{}); err != nil {
		f.t.Fatal(err)
	}
}

// outcome is what a command and the updater show once the channel is gone.
type outcome struct {
	f          *fixture
	command    *pending
	preference rules.Preference
	receipt    rules.Receipt
}

func (o *outcome) view() string {
	if o.preference.Status != "" {
		return string(o.preference.Status) + " " + o.preference.Code
	}
	if o.receipt.Status != "" {
		return string(o.receipt.Status) + " " + o.receipt.Code + "; " + summary(o.f.status().View)
	}
	return summary(o.f.status().View)
}

// writes are the effects that may still land after they were abandoned.
var writes = []rules.EffectKind{
	rules.DescribeNotice, rules.MarkSeen, rules.ResolveFailure, rules.WriteAutomatic, rules.WriteQuitPreference,
}

// unconfirmed is a lifetime that can confirm neither a hand-off nor its Close,
// however often it is asked.
func (f *fixture) unconfirmed() {
	f.t.Helper()
	if f.status().HandoffSafe {
		f.t.Fatal("safe to hand over an abandoned write")
	}
	for range 2 {
		if err := f.call(f.close).result(); !errors.Is(err, ErrUnconfirmed) {
			f.t.Fatalf("close %v", err)
		}
	}
}

// The view may have moved on since the write was handed out; the mark stays.
func TestAWriteAbandonedAfterTheViewMovedOn(t *testing.T) {
	f := setup(t, every())
	f.offered()
	acknowledged := f.acknowledge("noticed")
	f.take(rules.MarkSeen)
	check := f.call(f.check)
	f.reply(rules.Publish, rules.Done{})
	f.reply(rules.Discover, rules.Found{})
	f.drain()
	check.succeeds()
	before := f.status().View
	f.lose()
	acknowledged.succeeds()
	if after := f.status().View; after != before || after.Noticed {
		t.Fatalf("view %+v", after)
	}
	f.unconfirmed()
}

// TestWhatLosingTheChannelAnswers is the table of kinds. For each, the effect is
// left queued, so it certainly never left, or taken, so it may have happened.
func TestWhatLosingTheChannelAnswers(t *testing.T) {
	const (
		interrupted = "failed UPDATE_INTERRUPTED"
		notice      = "UPDATE_NOTICE_OUTCOME_UNKNOWN"
	)
	offered := func(o *outcome) { o.f.offered() }
	download := func(o *outcome) {
		o.f.offered()
		o.command = o.f.call(o.f.download)
		o.f.reply(rules.Publish, rules.Done{})
	}
	for _, tc := range []struct {
		kind  rules.EffectKind
		ports rules.Ports
		// reach leaves one effect of the kind queued.
		reach         func(*outcome)
		queued, taken string
	}{
		{rules.Publish, rules.Ports{}, func(o *outcome) {
			o.f.started(rules.Restored{})
			o.command = o.f.call(o.f.check)
		}, interrupted, "failed UPDATE_CHECK_FAILED"},
		{rules.RecoverRetained, rules.Ports{}, func(o *outcome) {
			o.command = o.f.call(o.f.initialize)
		}, "failed UPDATE_RECOVERY_UNAVAILABLE recovery", "failed UPDATE_RECOVERY_UNAVAILABLE recovery"},
		{rules.Discover, rules.Ports{}, func(o *outcome) {
			o.f.started(rules.Restored{})
			o.command = o.f.call(o.f.check)
			o.f.reply(rules.Publish, rules.Done{})
		}, interrupted, "failed UPDATE_CHECK_FAILED"},
		{rules.Transfer, rules.Ports{}, download, interrupted, "failed UPDATE_STAGING_OUTCOME_UNKNOWN recovery"},
		{rules.Import, rules.Ports{PrepareLocal: true}, func(o *outcome) {
			o.f.started(rules.Restored{})
			o.command = o.f.call(func(ctx context.Context) error {
				_, err := o.f.service.PrepareLocal(ctx, PrepareLocalCommand{})
				return err
			})
			o.f.reply(rules.Publish, rules.Done{})
		}, "failed UPDATE_LOCAL_IMPORT_UNAVAILABLE", "failed UPDATE_LOCAL_IMPORT_UNKNOWN recovery"},
		{rules.Retain, rules.Ports{}, func(o *outcome) {
			download(o)
			o.f.reply(rules.Transfer, rules.Staged{Package: staged})
		}, interrupted + " recovery", "failed UPDATE_STAGING_OUTCOME_UNKNOWN recovery"},
		{rules.SkipBuild, rules.Ports{}, func(o *outcome) {
			offered(o)
			o.command = o.f.call(func(ctx context.Context) error {
				_, err := o.f.service.Skip(ctx, SkipCommand{})
				return err
			})
		}, interrupted, "failed UPDATE_SKIP_OUTCOME_UNKNOWN recovery"},
		{rules.DeferBuild, rules.Ports{}, func(o *outcome) {
			offered(o)
			o.command = o.f.call(func(ctx context.Context) error {
				_, err := o.f.service.Later(ctx, LaterCommand{})
				return err
			})
		}, interrupted, "failed UPDATE_LATER_OUTCOME_UNKNOWN recovery"},
		{rules.Apply, rules.Ports{}, func(o *outcome) {
			o.f.retained()
			o.command = o.f.call(o.f.restart)
			o.f.reply(rules.Publish, rules.Done{})
		}, "ready UPDATE_HELPER_NOT_STARTED", "failed UPDATE_HANDOFF_UNKNOWN recovery"},
		{rules.RestorePrevious, rules.Ports{}, func(o *outcome) {
			o.f.started(rules.Restored{RollbackVersion: "1.0.0"})
			o.command = o.f.call(func(ctx context.Context) error {
				_, err := o.f.service.Restore(ctx, RestoreCommand{Action: rules.Rollback})
				return err
			})
			o.f.reply(rules.Publish, rules.Done{})
		}, "idle UPDATE_HELPER_NOT_STARTED", "failed UPDATE_HANDOFF_UNKNOWN recovery"},
		{rules.ApplyQuitting, rules.Ports{ReadOnQuit: true, ApplyOnQuit: true}, func(o *outcome) {
			o.f.retained()
			o.command = o.f.quit(&o.receipt, 9_000)
		}, "blocked UPDATE_QUIT_OWNER_UNAVAILABLE; ready UPDATE_QUIT_OWNER_UNAVAILABLE",
			"unknown UPDATE_HANDOFF_UNKNOWN; failed UPDATE_HANDOFF_UNKNOWN recovery"},
		{rules.DescribeNotice, rules.Ports{Notice: true}, func(o *outcome) {
			o.f.started(rules.Restored{})
			o.command = o.f.described()
		}, "available notice=UPDATE_INTERRUPTED", "available notice=" + notice},
		{rules.MarkSeen, every(), func(o *outcome) {
			offered(o)
			o.command = o.f.acknowledge("noticed")
		}, "available notice=UPDATE_INTERRUPTED", "available notice=" + notice},
		{rules.ResolveFailure, rules.Ports{Notice: true, FailureResolved: true}, func(o *outcome) {
			o.f.started(rules.Restored{})
			o.command = o.f.described()
		}, "available notice=UPDATE_INTERRUPTED", "available notice=" + notice},
		{rules.ReadAutomatic, rules.Ports{ReadAutomatic: true}, func(o *outcome) {
			o.command = o.f.call(o.f.initialize)
		}, "failed UPDATE_RECOVERY_UNAVAILABLE recovery automatic=UPDATE_AUTOMATIC_PREFERENCE_UNAVAILABLE",
			"failed UPDATE_RECOVERY_UNAVAILABLE recovery automatic=UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE"},
		{rules.ReadQuitPreference, rules.Ports{ReadOnQuit: true}, func(o *outcome) {
			o.command = o.f.call(o.f.initialize)
		}, "failed UPDATE_RECOVERY_UNAVAILABLE recovery quit=UPDATE_QUIT_PREFERENCE_UNAVAILABLE",
			"failed UPDATE_RECOVERY_UNAVAILABLE recovery quit=UPDATE_QUIT_PREFERENCE_UNREADABLE"},
		{rules.WriteAutomatic, every(), func(o *outcome) {
			o.f.started(rules.Restored{})
			o.command = o.f.call(func(ctx context.Context) error {
				result, err := o.f.service.SetAutomatic(ctx, SetAutomaticCommand{Enabled: true})
				if err == nil {
					o.preference = result.Preference
				}
				return err
			})
		}, "refused UPDATE_AUTOMATIC_PREFERENCE_UNAVAILABLE", "unknown UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN"},
		{rules.WriteQuitPreference, every(), func(o *outcome) {
			o.f.started(rules.Restored{})
			o.command = o.f.call(func(ctx context.Context) error {
				result, err := o.f.service.SetOnQuit(ctx, SetOnQuitCommand{Enabled: true})
				if err == nil {
					o.preference = result.Preference
				}
				return err
			})
		}, "refused UPDATE_QUIT_PREFERENCE_UNAVAILABLE", "unknown UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN"},
	} {
		for _, taken := range []bool{false, true} {
			want, name := tc.queued, string(tc.kind)+"/never handed out"
			if taken {
				want, name = tc.taken, string(tc.kind)+"/handed out"
			}
			t.Run(name, func(t *testing.T) {
				o := &outcome{f: setup(t, tc.ports)}
				tc.reach(o)
				if queued := o.f.service.outbox; len(queued) != 1 || queued[0].Kind != tc.kind {
					t.Fatalf("queued %v", kinds(queued))
				}
				if taken {
					o.f.take(tc.kind)
				}
				o.f.lose()
				o.command.succeeds()
				if got := o.view(); got != want {
					t.Fatalf("got  %q\nwant %q", got, want)
				}
				if len(o.f.service.issued) != 0 || o.f.status().Pending != 0 {
					t.Fatal("something is still outstanding")
				}
				// Only a write that was handed out may still land.
				if abandoned := taken && slices.Contains(writes, tc.kind); abandoned {
					o.f.unconfirmed()
				} else if err := o.f.call(o.f.close).result(); err != nil {
					t.Fatalf("close: %v", err)
				}
			})
		}
	}
}

// step is one effect of a flow, how the desktop would answer it, and what losing
// the channel at that point leaves.
type step struct {
	kind          rules.EffectKind
	answer        rules.Answer
	queued, taken string
}

// TestLosingTheChannelAtEveryPoint walks each flow and loses the channel before
// and after every hand-out. An effect that may have happened is unknown and
// needs recovery; one that never left is not.
func TestLosingTheChannelAtEveryPoint(t *testing.T) {
	const (
		staging = "failed UPDATE_STAGING_OUTCOME_UNKNOWN recovery"
		handoff = "failed UPDATE_HANDOFF_UNKNOWN recovery"
		stopped = "failed UPDATE_INTERRUPTED"
	)
	accepted := rules.Handoff{Status: rules.Accepted}
	for _, flow := range []struct {
		name  string
		start func(*outcome)
		steps []step
		// last is the view once every effect was answered.
		last string
	}{
		{"download and retention", func(o *outcome) {
			o.f.offered()
			o.command = o.f.call(o.f.download)
		}, []step{
			{rules.Publish, rules.Done{}, stopped, "available"},
			{rules.Transfer, rules.Staged{Package: staged}, stopped, staging},
			// Staging succeeded, so its leftovers need recovery.
			{rules.Retain, rules.Done{}, stopped + " recovery", staging},
			// The retention is confirmed; only its publication can be lost.
			{rules.Publish, rules.Done{}, "ready", staging},
		}, "ready"},
		{"restart", func(o *outcome) {
			o.f.retained()
			o.command = o.f.call(o.f.restart)
		}, []step{
			{rules.Publish, rules.Done{}, "ready UPDATE_HELPER_NOT_STARTED", "ready"},
			{rules.Apply, accepted, "ready UPDATE_HELPER_NOT_STARTED", handoff},
		}, "applying"},
		{"restore", func(o *outcome) {
			o.f.started(rules.Restored{RecoveryVersion: "1.0.0"})
			o.command = o.f.call(func(ctx context.Context) error {
				_, err := o.f.service.Restore(ctx, RestoreCommand{Action: rules.Recover})
				return err
			})
		}, []step{
			{rules.Publish, rules.Done{}, "recovery UPDATE_HELPER_NOT_STARTED", "recovery"},
			{rules.RestorePrevious, accepted, "recovery UPDATE_HELPER_NOT_STARTED", handoff},
		}, "applying"},
		{"quit", func(o *outcome) {
			o.f.retained()
			o.command = o.f.quit(&o.receipt, 9_000)
		}, []step{
			{rules.ApplyQuitting, accepted,
				"blocked UPDATE_QUIT_OWNER_UNAVAILABLE; ready UPDATE_QUIT_OWNER_UNAVAILABLE",
				"unknown UPDATE_HANDOFF_UNKNOWN; " + handoff},
		}, "accepted ; applying"},
	} {
		for point := 0; point <= len(flow.steps); point++ {
			for _, taken := range []bool{false, true} {
				if point == len(flow.steps) && taken {
					continue
				}
				want, name := flow.last, flow.name+"/after the last answer"
				if point < len(flow.steps) {
					want, name = flow.steps[point].queued, flow.name+"/queued "+string(flow.steps[point].kind)
					if taken {
						want, name = flow.steps[point].taken, flow.name+"/taken "+string(flow.steps[point].kind)
					}
				}
				t.Run(name, func(t *testing.T) {
					ports := rules.Ports{}
					if flow.name == "quit" {
						ports = rules.Ports{ReadOnQuit: true, ApplyOnQuit: true}
					}
					o := &outcome{f: setup(t, ports)}
					flow.start(o)
					for _, done := range flow.steps[:point] {
						o.f.reply(done.kind, done.answer)
					}
					if taken {
						o.f.take(flow.steps[point].kind)
					}
					o.f.lose()
					o.command.succeeds()
					got := o.view()
					if flow.name == "quit" && point == len(flow.steps) {
						got = string(o.receipt.Status) + " " + o.receipt.Code + "; " + summary(o.f.status().View)
					}
					if got != want {
						t.Fatalf("got  %q\nwant %q", got, want)
					}
				})
			}
		}
	}
}

func TestALostChannelRefusesNewWork(t *testing.T) {
	f := setup(t, every())
	f.offered()
	download := f.call(f.download)
	publication := f.take(rules.Publish)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// A second download joins nothing and completes at once.
	f.call(f.download).succeeds()
	consumer := f.consumer(ctx)
	f.lose()
	f.lose()
	download.succeeds()
	if err := ended(t, consumer); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("consumer %v", err)
	}
	if !f.status().Lost {
		t.Fatal("not marked")
	}
	for name, command := range map[string]func(context.Context) error{
		"check": f.check, "download": f.download, "restart": f.restart, "initialize": f.initialize,
	} {
		if err := command(context.Background()); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := f.service.ApplyOnQuit(context.Background(), ApplyOnQuitCommand{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("quit: %v", err)
	}
	if _, err := f.poll(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("next: %v", err)
	}
	if f.answer(publication.ID, rules.Done{}) != rules.NotOutstanding {
		t.Fatal("an answer after the loss was accepted")
	}
	if err := f.close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
}

// A replacement cannot vouch for the retained original, so the rules recover it
// although its retention never left.
func TestLosingTheChannelDuringAReplacement(t *testing.T) {
	for _, tc := range []struct {
		name     string
		imported bool
		want     string
	}{
		{"import queued", false, "ready UPDATE_LOCAL_IMPORT_UNAVAILABLE"},
		{"retention queued", true, "failed UPDATE_INTERRUPTED recovery"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t, rules.Ports{PrepareLocal: true})
			f.retained()
			p := f.call(func(ctx context.Context) error {
				_, err := f.service.PrepareLocal(ctx, PrepareLocalCommand{Replacing: true, BuildID: build})
				return err
			})
			f.reply(rules.Publish, rules.Done{})
			if tc.imported {
				next := staged
				next.Handle, next.BuildID = "next", strings.Repeat("d", 64)
				next.ArchiveSHA256, next.ArtifactSHA256 = strings.Repeat("e", 64), strings.Repeat("f", 64)
				f.reply(rules.Import, rules.Staged{Package: next})
			}
			f.lose()
			p.succeeds()
			if got := summary(f.status().View); got != tc.want {
				t.Fatalf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

// A queued retention means staging left an intent and files that nothing else
// cleans up. Nothing may start over them, and the rollback kept from earlier is
// not offered before they are reconciled.
func TestAQueuedRetentionLeavesRecovery(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ports rules.Ports
		reach func(*fixture) *pending
	}{
		{"download", rules.Ports{}, func(f *fixture) *pending {
			check := f.call(f.check)
			f.reply(rules.Publish, rules.Done{})
			f.reply(rules.Discover, found)
			f.drain()
			check.succeeds()
			p := f.call(f.download)
			f.reply(rules.Publish, rules.Done{})
			f.reply(rules.Transfer, rules.Staged{Package: staged})
			return p
		}},
		{"local import", rules.Ports{PrepareLocal: true}, func(f *fixture) *pending {
			p := f.call(func(ctx context.Context) error {
				_, err := f.service.PrepareLocal(ctx, PrepareLocalCommand{})
				return err
			})
			f.reply(rules.Publish, rules.Done{})
			f.reply(rules.Import, rules.Staged{Package: staged})
			return p
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t, tc.ports)
			f.started(rules.Restored{RollbackVersion: "1.0.0"})
			if f.status().View.RollbackVersion != "1.0.0" {
				t.Fatal("no rollback to keep")
			}
			p := tc.reach(f)
			f.lose()
			p.succeeds()
			view := f.status().View
			if got := summary(view); got != "failed UPDATE_INTERRUPTED recovery" || view.RollbackVersion != "" {
				t.Fatalf("view %q, rollback %q", got, view.RollbackVersion)
			}
			for _, command := range []rules.Command{
				{Kind: rules.Initialize}, {Kind: rules.Check, Manual: true}, {Kind: rules.ManualCheck},
				{Kind: rules.ScheduledCheck}, {Kind: rules.Download}, {Kind: rules.Skip}, {Kind: rules.Later},
				{Kind: rules.Restart}, {Kind: rules.ConfirmRestart, Version: "2.0.0"},
				{Kind: rules.Restore, Action: rules.Recover}, {Kind: rules.Restore, Action: rules.Rollback},
				{Kind: rules.PrepareLocal}, {Kind: rules.PrepareLocal, Replacing: true, BuildID: build},
			} {
				command.Call = 1_000
				if _, out := rules.Reduce(f.service.state, rules.Clock{Milliseconds: 1 << 40, Read: true}, command); len(out.Effects) != 0 {
					t.Errorf("%s started %v", command.Kind, kinds(out.Effects))
				}
			}
		})
	}
}

// An install the service started on its own is settled like an asked one.
func TestLosingTheChannelBeforeAnUnaskedInstall(t *testing.T) {
	f := setup(t, rules.Ports{ReadAutomatic: true})
	p := f.call(f.initialize)
	f.reply(rules.ReadAutomatic, confirmed(true, rules.DownloadAndInstall))
	f.reply(rules.RecoverRetained, rules.Restored{Retained: true, Package: staged})
	f.drain()
	p.succeeds()
	tick := f.call(func(ctx context.Context) error {
		_, err := f.service.ScheduledCheck(ctx, ScheduledCheckCommand{})
		return err
	})
	f.lose()
	tick.succeeds()
	if got := summary(f.status().View); got != "ready UPDATE_HELPER_NOT_STARTED" {
		t.Fatalf("view %q", got)
	}
}

func TestLosingTheChannelSettlesEveryLaneAtOnce(t *testing.T) {
	f := setup(t, every())
	f.offered()
	acknowledged := f.acknowledge("noticed")
	f.take(rules.MarkSeen)
	download := f.call(f.download)
	written := f.call(func(ctx context.Context) error {
		_, err := f.service.SetAutomatic(ctx, SetAutomaticCommand{Enabled: true})
		return err
	})
	closing := f.call(f.close)
	f.lose()
	for _, p := range []*pending{acknowledged, download, written} {
		p.succeeds()
	}
	// The pending Close covers the notice write that was handed out.
	if err := closing.result(); !errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("close %v", err)
	}
	if len(f.service.issued) != 0 || len(f.service.outbox) != 0 {
		t.Fatal("something is still outstanding")
	}
	f.idle()
	f.unconfirmed()
}
