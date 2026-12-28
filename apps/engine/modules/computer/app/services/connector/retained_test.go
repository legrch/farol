package connector_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// attachDouble records what it was asked to attach and the phase the attempt
// had then.
type attachDouble struct {
	store  *checkStoreDouble
	answer check.AttachmentRecord
	scopes []check.AppScope
	phases []check.Phase
	// during runs while the record is made; admitted is what stood after it.
	during   func()
	admitted bool
}

func (d *attachDouble) Attach(_ context.Context, scope check.AppScope, admit func() bool) check.AttachmentRecord {
	if d.during != nil {
		d.during()
	}
	d.admitted = admit()
	d.scopes, d.phases = append(d.scopes, scope), append(d.phases, d.store.entry().Phase)
	return d.answer
}

type pinging struct {
	owner       *connector.ConnectionCheckOwner
	store       *checkStoreDouble
	native      *checkNativeDouble
	slot        *slotDouble
	ready       *readyDouble
	attachments *attachDouble
}

// sentPing is a Ping over a proof, sent and ready to be confirmed. before
// changes what the check is prepared over.
func sentPing(t *testing.T, before func(*readyDouble)) pinging {
	t.Helper()
	owner, store, native, slot, ready := judging(t)
	native.binding.ProofCurrent, native.binding.ProofDigest, native.binding.ProofWorkspaceID = true, checkDigest, "work"
	attachments := &attachDouble{store: store, answer: check.AttachmentRecorded}
	owner.Judges(connector.CheckReadiness{Records: ready, Process: ready, Claims: ready, Recovered: ready,
		Attachments: attachments, BuildID: "build"})
	if before != nil {
		before(ready)
	}
	taken(t, owner, claiming, preparing, arming, sent)
	return pinging{owner, store, native, slot, ready, attachments}
}

func (p pinging) confirmed(t *testing.T, want check.AttachmentRecord) {
	t.Helper()
	entry, record, err := p.owner.Confirm(ctx, checkID)
	if err != nil || entry.Phase != check.Verified || entry.Receipt == nil || record != want {
		t.Fatal(entry.Phase, record, err)
	}
}

func TestAVerifiedCheckIsRecordedAfterItsDurablePhase(t *testing.T) {
	p := sentPing(t, nil)
	p.confirmed(t, check.AttachmentRecorded)
	want, folder := check.AppScope{TunnelID: "tunnel", ConnectorGeneration: 1, ComputerGeneration: 1, RuntimeGeneration: "live",
		ChallengeSHA256: checkDigest, BuildID: "build", AppName: "app"}, "work"
	want.WorkspaceID = &folder
	if len(p.attachments.scopes) != 1 || !p.attachments.scopes[0].Same(want) || p.attachments.phases[0] != check.Verified {
		t.Fatal(p.attachments.scopes, p.attachments.phases)
	}
	if p.slot.count() != 0 {
		t.Fatal("the check is still held")
	}
	// The desktop asks once: a repeat is refused and records nothing.
	if _, record, err := p.owner.Confirm(ctx, checkID); !errors.Is(err, check.ErrRefused) || record != "" || len(p.attachments.scopes) != 1 {
		t.Fatal(record, err, p.attachments.scopes)
	}
}

// Whatever the record came to, the attempt stays verified and no error is made.
func TestAFailedRecordChangesNothingOfTheVerifiedCheck(t *testing.T) {
	for _, answer := range []check.AttachmentRecord{check.AttachmentChanged, check.AttachmentUnsaved} {
		p := sentPing(t, nil)
		p.attachments.answer = answer
		p.confirmed(t, answer)
		if p.store.entry().Phase != check.Verified {
			t.Fatal(p.store.entry().Phase)
		}
	}
}

func TestNothingIsAttachedWithoutADurableVerifiedPhase(t *testing.T) {
	p := sentPing(t, nil)
	p.store.verify = errors.New("receipt ACK lost")
	if _, record, err := p.owner.Confirm(ctx, checkID); err == nil || record != "" || len(p.attachments.scopes) != 0 {
		t.Fatal(record, err, p.attachments.scopes)
	}
}

func TestSettingsThatMovedSinceThePreparationRecordNothing(t *testing.T) {
	const secure = "connectors.secureMcp."
	for name, row := range map[string]struct {
		path  string
		value any
	}{
		"computer generation":  {"computer.generation", uint64(2)},
		"folder":               {"computer.workspaces", []any{}},
		"verification":         {"setup.computer.verified.configRevision", uint64(9)},
		"tunnel":               {secure + "tunnelId", "other"},
		"connector generation": {secure + "generation", uint64(2)},
		"runtime generation":   {secure + "runtime.runtimeGeneration", "other"},
		"build":                {secure + "runtime.buildId", "other"},
		"challenge":            {secure + "challenge.challengeSha256", scopeDigest},
		"app":                  {secure + "chatgptApp.name", "Other"},
		"unreadable":           {"computer.generation", "none"},
	} {
		t.Run(name, func(t *testing.T) {
			p := sentPing(t, nil)
			p.ready.document = p.ready.document.With(row.path, row.value)
			p.confirmed(t, check.AttachmentChanged)
			if len(p.attachments.scopes) != 0 {
				t.Fatal("recorded over moved settings")
			}
		})
	}
}

func TestACheckOverAnUnverifiedFolderRecordsNothing(t *testing.T) {
	stale := func(d *readyDouble) {
		d.document = d.document.With("setup.computer.verified.configRevision", uint64(9))
	}
	p := sentPing(t, stale)
	p.confirmed(t, check.AttachmentUnverified)
	if len(p.attachments.scopes) != 0 {
		t.Fatal("recorded over an unverified folder")
	}
	// A verification that selects a folder since is not this check's.
	p = sentPing(t, stale)
	p.ready.document = p.ready.document.With("setup.computer.verified.configRevision", uint64(1))
	p.confirmed(t, check.AttachmentChanged)
}

func TestACheckTheStopEndedRecordsNothing(t *testing.T) {
	// Ended once its receipt was written.
	p := sentPing(t, nil)
	p.native.retiring = p.slot.end
	p.confirmed(t, check.AttachmentChanged)
	if len(p.attachments.scopes) != 0 {
		t.Fatal("recorded for an ended check")
	}
	// Ended before: the outcome is unknown and there is nothing to record.
	p = sentPing(t, nil)
	p.slot.end()
	if _, record, err := p.owner.Confirm(ctx, checkID); !errors.Is(err, check.ErrUnknown) || record != "" || len(p.attachments.scopes) != 0 {
		t.Fatal(record, err)
	}
}

// The Stop can end the check while its proof is read or its settings are
// written: the record is no longer admitted from then on.
func TestAStopDuringTheRecordWithdrawsIt(t *testing.T) {
	p := sentPing(t, nil)
	p.confirmed(t, check.AttachmentRecorded)
	if !p.attachments.admitted {
		t.Fatal("a standing check was not admitted")
	}
	p = sentPing(t, nil)
	p.attachments.during, p.attachments.answer = p.slot.end, check.AttachmentUnsaved
	p.confirmed(t, check.AttachmentChanged)
	if p.attachments.admitted || p.store.entry().Phase != check.Verified {
		t.Fatal("still admitted, or the verified attempt changed", p.store.entry().Phase)
	}
}

// A second confirm while the first is under way takes nothing from it.
func TestACompetingConfirmLeavesTheFirstItsRecord(t *testing.T) {
	p := sentPing(t, nil)
	p.native.retiring = func() {
		if _, record, err := p.owner.Confirm(ctx, checkID); !errors.Is(err, check.ErrRefused) || record != "" {
			t.Error("the second confirm", record, err)
		}
		if p.slot.count() == 0 {
			t.Error("the second confirm ended the hold of the first")
		}
	}
	p.confirmed(t, check.AttachmentRecorded)
	if len(p.attachments.scopes) != 1 {
		t.Fatal(p.attachments.scopes)
	}
}

// What was prepared over is in memory alone: an owner that did not prepare the
// check, or saw no runtime then, has nothing to hold its proof against.
func TestAnEngineWithoutTheFrozenValueRecordsNothing(t *testing.T) {
	p := sentPing(t, nil)
	next := connector.NewConnectionCheckOwner(p.store, p.native, scopes,
		connector.ConnectionCheckScope{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"})
	next.Judges(connector.CheckReadiness{Records: p.ready, Process: p.ready, Claims: p.ready, Recovered: p.ready,
		Attachments: p.attachments, BuildID: "build"})
	p.owner = next
	p.confirmed(t, check.AttachmentChanged)

	owner, store, native, _, ready := judging(t)
	native.binding.ProofCurrent, native.binding.ProofDigest, native.binding.ProofWorkspaceID = true, checkDigest, "work"
	attachments := &attachDouble{store: store}
	owner.Judges(connector.CheckReadiness{Records: ready, Process: ready, Claims: ready, Recovered: ready,
		Attachments: attachments, BuildID: "build"})
	taken(t, owner, claiming)
	saved := ready.document
	ready.document = saved.With("connectors.secureMcp.runtime", nil)
	taken(t, owner, preparing, arming, sent)
	ready.document = saved
	pinging{owner: owner}.confirmed(t, check.AttachmentChanged)
	if len(p.attachments.scopes) != 0 || len(attachments.scopes) != 0 {
		t.Fatal("recorded without a frozen value")
	}
}
