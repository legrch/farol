package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	updaterapp "github.com/legrch/farol/apps/engine/modules/release/app/services/updater"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	d "github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	protocolnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
)

const (
	savedRecoveryID    = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	savedProfileDigest = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
)

// This fixture represents serialized port observations, not native filesystem,
// process, lock, helper, or installed-update evidence.
type applyHost struct {
	*offlineHost
	beforeSaved               func() error
	onInventory               func()
	recoveryID, profileDigest string
	inventoryChanged          bool
	repair                    bool
}

func (h applyHost) RecoveryID() string    { return h.recoveryID }
func (h applyHost) ProfileDigest() string { return h.profileDigest }

func (h applyHost) CheckInventory(context.Context) error {
	if h.onInventory != nil {
		h.onInventory()
	}
	if h.inventoryChanged {
		return errDisk
	}
	return nil
}

func (h applyHost) CheckVacant(ctx context.Context, r, slot string) error {
	if !h.held || ctx.Err() != nil || r != root || slot != userSlot || h.pending != nil || h.repair {
		return errDisk
	}
	return nil
}

func (h applyHost) LocalSource(_ context.Context, expected release.Build) (string, string, string, selection.Running, error) {
	if expected != before {
		return "", "", "", selection.Running{}, errDisk
	}
	running := starting(before, nil).Running
	running.Artifact = before.Digest
	switch h.bad {
	case "missing measurement":
		running.Artifact = ""
	case "different measurement":
		running.Artifact = after.Digest
	}
	return "/Users/somebody", root, userSlot, running, nil
}
func (h applyHost) LeaseIdentity(context.Context) (release.HelperIdentity, error) {
	return release.HelperIdentity{Device: "7", Inode: "8"}, nil
}
func (h applyHost) Verify(ctx context.Context) error {
	if h.held {
		return h.offlineHost.Verify(ctx)
	}
	if h.saves != 1 {
		return errDisk
	}
	return nil
}
func (h applyHost) VerifySaved(context.Context) error {
	if h.saves != 1 {
		return errDisk
	}
	return h.beforeSaved()
}
func (h applyHost) Observe(_ context.Context, _ release.HelperSelfIdentity) (updater.Closure, error) {
	if h.bad == "changed receipt" {
		return updater.Closure{}, errDisk
	}
	return updater.Closure{Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "at", LastQuitSHA256: "receipt", StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}}, Desktop: release.HelperSelfIdentity{PID: 45, ProcessStart: "previous"}, ProcessGone: true, Drained: true, MarkerAbsent: true}, nil
}

type applyImage struct{ *localImage }

func (applyImage) Image() d.Image { return d.Image{Slot: userSlot} }

type applyRecords struct {
	*handoffRecords
	host     *offlineHost
	onMarker func()
}

func (r *applyRecords) Marker(root string) (*settled.Marker, error) {
	marker, err := r.handoffRecords.Marker(root)
	if r.onMarker != nil {
		r.onMarker()
	}
	return marker, err
}

func (r *applyRecords) Allocate(_ context.Context, _ string, op release.Operation, _ bool, current func() bool) (*d.Identity, error) {
	if !current() || op != restart {
		return nil, errDisk
	}
	r.host.folders[op.ID] = repo.DeliveryFound{Identity: made, Private: true}
	r.entries = []string{settled.Binding}
	return &made, nil
}

type applyFresh struct {
	localImportHost
	records *applyRecords
}

func (h applyFresh) ForOwner(repo.DeliveryOwner) repo.FreshOffers { return h }
func (h applyFresh) OfferNew(root string, value d.Ready, expected d.Intent) (string, error) {
	record, err := h.localImportHost.OfferNew(root, value, expected)
	if err == nil {
		h.records.ready = &settled.Kept{ID: value.ID, Handle: value.Handle, Manifest: []byte(readyManifest)}
		h.records.record = settled.Record{Digest: record, Written: 1}
	}
	return record, err
}

type applyFolders struct{ *offlineHost }

func (h applyFolders) Look(r, folder string) (*repo.DeliveryFound, error) {
	if r == "/unpacked" && folder == "Farol.app" || r == root+"/"+name && folder == settled.Copy {
		return &repo.DeliveryFound{Identity: made, Private: true}, nil
	}
	return h.offlineHost.Look(r, folder)
}

type applyPackages struct {
	*offlineHost
	records *applyRecords
}

func (p applyPackages) Open(ctx context.Context, folder, handle string, manifest selection.Manifest) (string, client.PackageExtraction, error) {
	app, extraction, err := p.offlineHost.Open(ctx, folder, handle, manifest)
	if err != nil {
		return "", nil, err
	}
	return app, applyExtraction{PackageExtraction: extraction, records: p.records}, nil
}

type applyExtraction struct {
	client.PackageExtraction
	records *applyRecords
}

func (applyExtraction) Root() string                     { return "/unpacked" }
func (applyExtraction) MatchesBundle(id d.Identity) bool { return id == made }
func (x applyExtraction) Place(ctx context.Context, _, _, _ string, fence func(context.Context) error) error {
	if err := fence(ctx); err != nil {
		return err
	}
	x.records.entries = []string{settled.Binding, settled.Copy}
	return nil
}

type applyParser struct{ fault string }

func (p applyParser) Parse(_ context.Context, input []byte) (release.HelperRequest, error) {
	var req release.HelperRequest
	if p.fault == "invalid request" {
		return req, errDisk
	}
	err := json.Unmarshal(input, &req)
	if p.fault == "changed request" {
		req.LeaseIdentity.Inode = "9"
	}
	return req, err
}

type applyTransfer struct {
	slot    *handoffSlot
	records *applyRecords
	fault   string
	calls   int
	input   []byte
	record  string
	closure updater.Closure
	ok      bool
}

func (f *applyTransfer) Complete(ctx context.Context, session *updater.ClosedCommand, input []byte, record string, observer capability.ClosedObserver) (release.HelperSelfIdentity, error) {
	f.calls++
	f.input = append([]byte(nil), input...)
	f.record = record
	f.closure, f.ok = session.BeginHandoff()
	if !f.ok {
		return release.HelperSelfIdentity{}, errDisk
	}
	f.slot.source = false
	child := release.HelperSelfIdentity{PID: 47, ProcessStart: "helper"}
	if f.fault == "lost response" {
		return release.HelperSelfIdentity{}, errDisk
	}
	if f.fault == "missing observation" {
		return child, nil
	}
	r := f.records
	r.ready.Named = true
	r.ready.Helper = &release.Helper{PID: child.PID, ProcessStart: child.ProcessStart}
	r.record.Digest = "spawn-record"
	r.journal = &release.Journal{Operation: restart, Phase: "verified"}
	if _, err := observer.Installed(ctx, restart, r.record.Digest, child); err != nil {
		return release.HelperSelfIdentity{}, err
	}
	if f.fault == "other helper" {
		child.ProcessStart = "other"
	}
	return child, nil
}

func TestLocalUpdateAppliesOneAdmittedSession(t *testing.T) {
	for _, fault := range []string{"none", "repair during marker", "prior intent", "intent during backup", "intent before import", "inventory before import", "missing recovery", "invalid recovery", "other recovery", "missing digest", "invalid digest", "backup changed", "changed recovery", "changed digest", "slot", "journal", "record", "receipt", "backup", "missing observation", "other helper", "lost response", "encode", "empty", "oversize", "canceled", "invalid request", "changed request", "mutated request", "missing measurement", "different measurement", "not enclosed", "half record"} {
		t.Run(fault, func(t *testing.T) {
			o, h, _, session := offlineFixture(t)
			if fault == "missing measurement" || fault == "different measurement" || fault == "backup changed" || fault == "not enclosed" {
				h.bad = fault
			}
			r := &applyRecords{handoffRecords: &handoffRecords{settling: &h.update, valid: true}, host: h}
			s := o.Service
			s.Updates, s.Folders, s.Packages = r, applyFolders{h}, applyPackages{h, r}
			fresh := applyFresh{localImportHost: localImportHost{h.machine}, records: r}
			s.Local, s.Fresh = fresh, fresh
			manifest, valid := selection.ReadPublished([]byte(readyManifest), s.Pin)
			if !valid {
				t.Fatal("invalid fixture manifest")
			}
			approved := applyImage{&localImage{h.machine, manifest}}
			s = NewLocal(s.Dependencies, approved)
			o.Service = s
			slot := &handoffSlot{source: true, target: true}
			s.Slot = slot
			var captured release.HelperRequest
			savedChecks := 0
			host := &applyHost{offlineHost: h, recoveryID: savedRecoveryID, profileDigest: savedProfileDigest}
			prior := abandoned().pending
			conflict := func() { h.pending = prior }
			switch fault {
			case "repair during marker":
				r.onMarker = func() {
					if h.saves == 1 && h.cleaned == 0 && h.held {
						host.repair = true
					}
				}
			case "prior intent":
				conflict()
			case "intent during backup":
				h.onSave = conflict
			case "intent before import":
				host.onInventory = conflict
			case "inventory before import":
				host.inventoryChanged = true
			case "missing recovery":
				host.recoveryID = ""
			case "invalid recovery":
				host.recoveryID = strings.ToUpper(savedRecoveryID)
			case "other recovery":
				host.recoveryID = strings.Repeat("3", 32)
			case "missing digest":
				host.profileDigest = ""
			case "invalid digest":
				host.profileDigest = strings.ToUpper(savedProfileDigest)
			}
			host.beforeSaved = func() error {
				savedChecks++
				switch fault {
				case "changed recovery":
					host.recoveryID = strings.Repeat("3", 32)
				case "changed digest":
					host.profileDigest = strings.Repeat("b", 64)
				case "slot":
					slot.target = false
				case "journal":
					r.journal.Phase = "new_installed"
				case "record":
					r.record.Digest = "other"
				case "receipt":
					h.bad = "changed receipt"
				case "backup":
					return errDisk
				}
				return nil
			}
			o.Owner, o.Backup = host, host
			transfer := &applyTransfer{slot: slot, records: r, fault: fault}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			flow := LocalUpdate{Offline: o, Transfer: transfer, Parser: applyParser{fault}, Encode: func(req release.HelperRequest) ([]byte, error) {
				if r.ready.Preparation == nil || r.ready.Operation != nil {
					t.Fatal("published dispatch before encoding")
				}
				if owner, err := h.Claim(root); owner != nil || err == nil {
					t.Fatal("another writer entered between two steps")
				}
				switch fault {
				case "encode":
					return nil, errDisk
				case "empty":
					return nil, nil
				case "oversize":
					return make([]byte, 8193), nil
				case "canceled":
					cancel()
				case "half record":
					h.broken = true
				case "mutated request":
					req.Predecessor.LastQuitSHA256 = "other"
				}
				captured = req
				return json.Marshal(req)
			}}
			copy := *session
			cmd := ApplyCommand{RecoveryID: savedRecoveryID, Session: session, Source: before, Path: "/archive", Manifest: []byte(readyManifest)}
			got, err := flow.Apply(ctx, cmd)
			// The helper can still be at work: the claim stays with the owner.
			if h.held != (h.enclosed != nil) || h.claims > 1 {
				t.Fatal("the command gave its claim up or made another", h.held, h.claims)
			}
			h.end()
			if fault != "none" {
				var failure *d.Failure
				calls, checks := 1, 1
				switch fault {
				case "repair during marker":
					if !host.repair || h.saves != 1 || h.cleaned != 0 || h.claims == 0 || h.held || h.releases != h.claims || len(h.steps) != 0 || len(h.update.steps) != 0 || r.ready != nil {
						t.Fatal("repair appeared during marker read", host.repair, h.saves, h.cleaned, h.claims, h.releases, h.steps, h.update.steps)
					}
					calls, checks = 0, 0
				case "prior intent", "intent during backup", "intent before import":
					saves, cleanups := 1, 0
					if fault == "prior intent" {
						saves = 0
					}
					if fault == "intent before import" {
						cleanups = 1
					}
					if h.claims == 0 || h.held || h.releases != h.claims || h.saves != saves || h.cleaned != cleanups || h.pending != prior || len(h.steps) != 0 || len(h.update.steps) != 0 || r.ready != nil {
						t.Fatalf("conflicting intent: claims %d/%d, saves %d, cleanups %d, pending %+v, steps %v / %v", h.claims, h.releases, h.saves, h.cleaned, h.pending, h.steps, h.update.steps)
					}
					calls, checks = 0, 0
				case "inventory before import", "missing recovery", "invalid recovery", "other recovery", "missing digest", "invalid digest", "backup changed":
					if h.saves != 1 || h.verified != 1 || slices.Contains(h.steps, "local") || r.ready != nil {
						t.Fatal("invalid recovery evidence reached import", h.steps)
					}
					calls, checks = 0, 0
				case "not enclosed":
					if h.claims != 1 || h.held || h.releases != 1 || h.saves != 0 || len(h.update.steps) != 0 {
						t.Fatal("a claim without an owner was used", h.claims, h.releases)
					}
					calls, checks = 0, 0
				case "missing measurement", "different measurement":
					if h.claims != 0 || h.saves != 0 || len(h.update.steps) != 0 {
						t.Fatal("incomplete source reached recovery")
					}
					calls, checks = 0, 0
				case "encode", "empty", "oversize", "canceled", "half record", "invalid request", "changed request", "mutated request":
					calls, checks = 0, 0
					if r.ready.Operation != nil || r.ready.Preparation == nil || *r.ready.Preparation != restart || r.ready.Staged == nil || *r.ready.Staged != made || slices.Contains(h.update.steps, "ready operation") {
						t.Fatal("failed encoding left an ambiguous launch", r.ready, h.update.steps)
					}
					// Start a different owner over the retained preparation. No
					// process or reboot observation is needed to offer it again.
					fresh, successor, start, next := offlineFixture(t)
					successor.folders = h.folders
					fresh.Service.Updates = r
					recovered, err := fresh.Settle(t.Context(), start, next)
					if err != nil || recovered == nil || recovered.Outcome != Offered || r.ready.Preparation != nil || r.ready.Operation != nil || r.ready.Staged != nil {
						t.Fatal("fresh owner could not recover the offer", recovered, err, r.steps)
					}
				case "missing observation", "lost response":
					checks = 0
				}
				// An intent that was there before the first write is a refusal.
				if got != nil || !errors.As(err, &failure) || failure.Unknown == (fault == "prior intent") || transfer.calls != calls || savedChecks != checks {
					t.Fatalf("got %+v, err %v, calls %d, saved checks %d", got, err, transfer.calls, savedChecks)
				}
			} else {
				if err != nil || got == nil || savedChecks != 1 {
					t.Fatalf("apply = %+v, %v; steps %v / %v", got, err, h.steps, h.update.steps)
				}
				if got.RecoveryID != savedRecoveryID || got.ProfileDigest != savedProfileDigest || got.Operation != restart || got.Helper != (release.HelperSelfIdentity{PID: 47, ProcessStart: "helper"}) {
					t.Fatalf("result = %+v", got)
				}
				if transfer.calls != 1 || !transfer.ok || transfer.record != "ready operation" {
					t.Fatalf("transfer = %+v", transfer)
				}
				if captured.OperationID != restart.ID || captured.Source != release.HelperBuild(before) || captured.Target != release.HelperBuild(after) || captured.StagedIdentity != (release.HelperIdentity{Device: made.Device, Inode: made.Inode}) || captured.StagedBirth != made.Birth || captured.Relaunch || captured.Predecessor == nil || *captured.Predecessor != transfer.closure.Receipt || transfer.closure.Desktop != (release.HelperSelfIdentity{PID: 45, ProcessStart: "previous"}) {
					t.Fatalf("request = %+v, closure = %+v", captured, transfer.closure)
				}
				var encoded release.HelperRequest
				if err := json.Unmarshal(transfer.input, &encoded); err != nil || !reflect.DeepEqual(encoded, captured) {
					t.Fatalf("encoded = %+v, %v", encoded, err)
				}
				if !slices.Contains(h.steps, "local") || !slices.Contains(h.steps, "offer") || !slices.Contains(h.update.steps, "ready preparation") || !slices.Contains(h.update.steps, "ready operation") {
					t.Fatalf("missing phase: %v / %v", h.steps, h.update.steps)
				}
			}
			steps, writes, calls := len(h.steps), len(h.update.steps), transfer.calls
			saves, cleanups := h.saves, h.cleaned
			cmd.Session = &copy
			if again, err := flow.Apply(t.Context(), cmd); err == nil || again != nil {
				t.Fatalf("replay = %+v, %v", again, err)
			}
			if len(h.steps) != steps || len(h.update.steps) != writes || transfer.calls != calls || h.saves != saves || h.cleaned != cleanups {
				t.Fatal("replay made an effect")
			}
		})
	}
}

// The two native boundaries are simulated. All protocol and delivery transitions
// remain real application calls over serialized fixture observations.
type bridgeHost struct {
	applyHost
	source release.Build
	fault  string
	events []string
}

func (h bridgeHost) LocalSource(_ context.Context, expected release.Build) (string, string, string, selection.Running, error) {
	if expected != h.source {
		return "", "", "", selection.Running{}, errDisk
	}
	running := starting(h.source, nil).Running
	running.Artifact = h.source.Digest
	return "/Users/somebody", root, userSlot, running, nil
}
func (h bridgeHost) closure() updater.Closure {
	return updater.Closure{Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "at", LastQuitSHA256: sixtyFour, StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}}, Desktop: release.HelperSelfIdentity{PID: 45, ProcessStart: "previous"}, ProcessGone: true, Drained: true, MarkerAbsent: true}
}
func (h *bridgeHost) Verify(ctx context.Context) error {
	if slices.Contains(h.events, "ack") {
		h.events = append(h.events, "verify")
	}
	return h.applyHost.Verify(ctx)
}
func (h *bridgeHost) VerifySaved(ctx context.Context) error {
	h.events = append(h.events, "verify saved")
	return h.applyHost.VerifySaved(ctx)
}
func (h *bridgeHost) Observe(_ context.Context, child release.HelperSelfIdentity) (updater.Closure, error) {
	if len(h.events) == 0 && child == (release.HelperSelfIdentity{}) {
		h.events = append(h.events, "current")
	}
	if child.PID > 1 && slices.Contains(h.events, "ack") {
		// Change the contents at the second observation, keeping the wrapper
		// ID and the recorded profile digest intact.
		if h.events[len(h.events)-1] == "observe" {
			exited := slices.Contains(h.events, "wait")
			if (h.fault == "inventory at ack" && !exited) || (h.fault == "inventory after exit" && exited) {
				h.inventoryChanged = true
			}
		}
		h.events = append(h.events, "observe")
	}
	return h.closure(), nil
}
func (h *bridgeHost) CheckInventory(ctx context.Context) error {
	h.events = append(h.events, "inventory")
	return h.applyHost.CheckInventory(ctx)
}
func (h bridgeHost) ObserveOffline(_ context.Context, child release.HelperSelfIdentity) (updater.Closure, error) {
	if !h.held || child != (release.HelperSelfIdentity{}) {
		return updater.Closure{}, errDisk
	}
	return h.closure(), nil
}
func (h bridgeHost) Preserve(_ context.Context, r, slot string, b release.Build, proof updater.Closure) error {
	h.saves++
	if h.saves != 1 || !h.held || r != root || slot != userSlot || b != h.source || proof != h.closure() {
		return errDisk
	}
	return nil
}

type bridgeRecords struct {
	*applyRecords
	operation release.Operation
	writes    []string
	helpers   []release.Helper
}

func (r *bridgeRecords) Allocate(_ context.Context, _ string, op release.Operation, _ bool, current func() bool) (*d.Identity, error) {
	if !current() || op != r.operation {
		return nil, errDisk
	}
	r.host.folders[op.ID] = repo.DeliveryFound{Identity: made, Private: true}
	r.entries = []string{settled.Binding}
	return &made, nil
}
func (r *bridgeRecords) Keep(_ string, value settled.Kept, expected string) (string, error) {
	if expected != r.record.Digest {
		return "", errDisk
	}
	if value.Operation != nil {
		r.steps = append(r.steps, "ready operation")
	} else if value.Preparation != nil {
		r.steps = append(r.steps, "ready preparation")
	}
	digest := strings.Repeat(string(rune('b'+len(r.writes))), 64)
	r.writes = append(r.writes, digest)
	if value.Helper != nil {
		r.helpers = append(r.helpers, *value.Helper)
	}
	r.ready, r.record.Digest = &value, digest
	return digest, nil
}

type bridgeSlot struct {
	source    release.Build
	installed bool
}

func (s *bridgeSlot) Holds(_ context.Context, path string, build release.Build) (bool, error) {
	if path == userSlot {
		return (!s.installed && build == s.source) || (s.installed && build == after), nil
	}
	return build == after, nil
}

type bridgeExchange struct {
	host                         *bridgeHost
	binder                       protocolapp.Binder
	records                      *bridgeRecords
	slot                         *bridgeSlot
	fault                        string
	calls, continuations, waits  int
	confirmCalled, confirmFailed bool
	entered                      bool
	child                        release.HelperSelfIdentity
}

func (x *bridgeExchange) Exchange(ctx context.Context, input []byte, lease release.HelperIdentity, target release.Build, preflight func(context.Context) error, before func(context.Context, release.HelperSelfIdentity) error, confirm func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error)) error {
	x.calls++
	if lease != (release.HelperIdentity{Device: "7", Inode: "8"}) || target != x.records.operation.Target {
		return errDisk
	}
	if err := preflight(ctx); err != nil {
		return err
	}
	x.child = release.HelperSelfIdentity{PID: 47, ProcessStart: "helper"}
	x.rival()
	if err := before(ctx, x.child); err != nil {
		return err
	}
	x.rival()
	p, err := x.binder.Bind(ctx, input)
	if err != nil {
		return err
	}
	ack, err := p.BuildHandoff(ctx, protocolapp.ClosedPredecessorReady, nil)
	if err != nil {
		return err
	}
	switch x.fault {
	case "wrong ack":
		ack = []byte("wrong")
	case "missing ack":
		ack = nil
	case "refused":
		code := "process_identity"
		if ack, err = p.BuildHandoff(ctx, protocolapp.Refused, &code); err != nil {
			return err
		}
	case "stale pair":
		x.host.recoveryID = strings.Repeat("7", 32)
	case "stale ready":
		x.records.record.Digest = strings.Repeat("f", 64)
	}
	x.host.events = append(x.host.events, "ack")
	frame, err := confirm(ctx, x.child, ack)
	x.rival()
	x.confirmCalled, x.confirmFailed = true, err != nil
	if len(frame) > 0 {
		x.host.events = append(x.host.events, "continue")
		x.continuations++
	}
	if err != nil {
		return err
	}
	if len(frame) == 0 || p.ValidateContinuation(ctx, frame) != nil {
		return errDisk
	}
	return nil
}

// rival is another writer that asks for the claim while the helper is started,
// is let go on, and works.
func (x *bridgeExchange) rival() {
	if owner, err := x.host.Claim(root); owner != nil || err == nil {
		x.entered = true
	}
}
func (x *bridgeExchange) WaitClosed(_ context.Context, child release.HelperSelfIdentity) (client.ClosedExit, error) {
	x.host.events = append(x.host.events, "wait")
	x.waits++
	x.rival()
	x.slot.installed = true
	x.records.journal = &release.Journal{Operation: x.records.operation, Phase: "verified"}
	code := 0
	return client.ClosedExit{Helper: child, Code: &code, Output: []byte(`{"phase": "verified", "operationId": "` + name + `"}` + "\n")}, nil
}

func TestLocalUpdateBridgesRealClosedProtocol(t *testing.T) {
	for _, fault := range []string{"none", "inventory at ack", "inventory after exit", "ready during ack inventory", "ready during exit inventory", "cancel during ack inventory", "cancel during exit inventory", "wrong ack", "missing ack", "stale ready", "stale pair", "cleanup", "duplicate callback", "canceled after exit"} {
		t.Run(fault, func(t *testing.T) {
			source := release.Build{Digest: strings.Repeat("d", 64), Version: before.Version, BuildID: strings.Repeat("e", 64)}
			op := release.Operation{ID: name, Source: source, Target: after}
			o, h, _, session := offlineFixture(t)
			h.update.slot = source
			base := &applyRecords{handoffRecords: &handoffRecords{settling: &h.update, valid: true}, host: h}
			records := &bridgeRecords{applyRecords: base, operation: op}
			s := o.Service
			s.Updates, s.Folders, s.Packages = records, applyFolders{h}, applyPackages{h, base}
			fresh := applyFresh{localImportHost: localImportHost{h.machine}, records: base}
			s.Local, s.Fresh = fresh, fresh
			manifest, ok := selection.ReadPublished([]byte(readyManifest), s.Pin)
			if !ok {
				t.Fatal("invalid manifest")
			}
			approved := applyImage{&localImage{h.machine, manifest}}
			s = NewLocal(s.Dependencies, approved)
			o.Service = s
			slot := &bridgeSlot{source: source}
			s.Slot = slot
			host := &bridgeHost{applyHost: applyHost{offlineHost: h, recoveryID: savedRecoveryID, profileDigest: savedProfileDigest, beforeSaved: func() error { return nil }}, source: source, fault: fault}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			changeReady := fault == "ready during ack inventory" || fault == "ready during exit inventory"
			cancelDuringRead := fault == "cancel during ack inventory" || fault == "cancel during exit inventory"
			changeAfterExit := fault == "ready during exit inventory" || fault == "cancel during exit inventory"
			foreignDigest := strings.Repeat("f", 64)
			if changeReady || cancelDuringRead {
				// Interrupt the last inventory read of this phase. The saved
				// pair, installed slot and inventory still agree.
				host.onInventory = func() {
					if !slices.Contains(host.events, "ack") || changeAfterExit != slices.Contains(host.events, "wait") {
						return
					}
					if len(records.writes) != 4 || records.record.Digest != records.writes[3] {
						t.Fatal("expected the named helper record before inventory")
					}
					if !h.held {
						t.Fatal("delivery claim released before inventory")
					}
					host.onInventory = nil
					if cancelDuringRead {
						claims, releases := h.claims, h.releases
						cancel()
						if !h.held || claims != h.claims || releases != h.releases {
							t.Fatal("cancellation released the active inventory claim")
						}
					} else {
						records.record.Digest = foreignDigest
					}
				}
			}
			o.Owner, o.Backup = host, host
			parser := inputapp.NewRequests(inputnative.JSONDecoder{})
			binder := protocolapp.Binder{Parser: parser, Codec: protocolnative.JSONCodec{}}
			exchange := &bridgeExchange{host: host, binder: binder, records: records, slot: slot, fault: fault}
			flow := LocalUpdate{Offline: o, Encode: inputnative.EncodeClosed, Parser: parser, Transfer: updaterapp.Transfer{Protocols: binder, Exchange: exchange, Process: exchange}}
			session = updater.RequestClosedUpdate()
			copy := *session
			cmd := ApplyCommand{RecoveryID: savedRecoveryID, Session: session, Source: source, Path: "/archive", Manifest: []byte(readyManifest)}
			opens := 0
			installation := Installation{Now: time.Now, WithOwner: func(active context.Context, _ *updater.ClosedCommand, prepare func(context.Context, client.ClosedSite) (time.Time, error), run func(context.Context, LocalUpdate) error) error {
				opens++
				defer h.end()
				if _, err := prepare(active, &siteFake{}); err != nil {
					return err
				}
				if err := run(active, flow); err != nil {
					return err
				}
				switch fault {
				case "cleanup":
					return errDisk
				case "duplicate callback":
					if run(active, flow) == nil {
						t.Fatal("admitted duplicate handler")
					}
				case "canceled after exit":
					cancel()
				}
				return nil
			}}
			got, err := installation.Run(ctx, cmd)
			if h.held || h.claims != 1 || h.releases != 1 || host.onInventory != nil {
				t.Fatal("incomplete inventory or leaked delivery claim", h.claims, h.releases)
			}
			if exchange.entered || h.rivals != 3+exchange.waits {
				t.Fatal("another writer entered during the installation", h.rivals)
			}
			if !exchange.confirmCalled {
				t.Fatal("missed ACK observation")
			}
			if fault == "none" {
				if err != nil || got == nil || got.Operation != op || got.Helper != exchange.child || got.RecoveryID != savedRecoveryID || got.ProfileDigest != savedProfileDigest || exchange.continuations != 1 || exchange.waits != 1 || records.journal == nil || records.journal.Phase != "verified" {
					t.Fatalf("got %+v, %v; exchange %+v", got, err, exchange)
				}
			} else {
				var failure *d.Failure
				wantContinuation := 0
				if fault == "inventory after exit" || changeAfterExit || fault == "cleanup" || fault == "duplicate callback" || fault == "canceled after exit" {
					wantContinuation = 1
				}
				if !errors.As(err, &failure) || !failure.Unknown || got != nil || exchange.confirmFailed != (wantContinuation == 0) || exchange.continuations != wantContinuation || exchange.waits != wantContinuation {
					t.Fatalf("fault admitted: %+v, %v; exchange %+v", got, err, exchange)
				}
			}
			if fault == "none" || fault == "inventory at ack" || fault == "inventory after exit" {
				want := []string{"current", "inventory", "ack", "verify", "observe", "observe", "inventory"}
				if fault != "inventory at ack" {
					want = append(want, "continue", "wait", "verify saved", "observe", "observe", "inventory")
				}
				if !slices.Equal(host.events, want) || host.recoveryID != savedRecoveryID || host.profileDigest != savedProfileDigest {
					t.Fatalf("inventory observations: %v, want %v", host.events, want)
				}
			}
			if exchange.calls != 1 || len(records.helpers) != 2 || records.helpers[0] != (release.Helper{PID: 47}) || records.helpers[1] != (release.Helper{PID: 47, ProcessStart: "helper"}) || len(records.writes) != 4 || !slices.Equal(records.writes, []string{strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64), strings.Repeat("e", 64)}) {
				t.Fatalf("digest chain: %v / %+v calls %d", records.writes, records.helpers, exchange.calls)
			}
			cmd.Session = &copy
			if again, err := installation.Run(t.Context(), cmd); err == nil || again != nil || exchange.calls != 1 || opens != 1 {
				t.Fatalf("replay = %+v, %v", again, err)
			}
			if changeReady {
				offer := slices.Index(h.steps, "offer")
				if offer < 0 || slices.Contains(h.steps[offer+1:], "offer") || len(records.writes) != 4 || records.record.Digest != foreignDigest {
					t.Fatalf("unexpected publication: %v, %v, %v", records.record, records.writes, h.steps)
				}
				if host.recoveryID != savedRecoveryID || host.profileDigest != savedProfileDigest || slot.installed != changeAfterExit {
					t.Fatal("saved pair or installed slot changed")
				}
			}
		})
	}
}
