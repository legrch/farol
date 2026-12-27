package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	d "github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// This fixture represents serialized port observations, not native filesystem,
// process, lock, helper, or installed-update evidence.
type applyHost struct {
	*offlineHost
	beforeSaved func() error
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
	host *offlineHost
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
	for _, fault := range []string{"none", "slot", "journal", "record", "receipt", "backup", "missing observation", "other helper", "lost response", "encode", "empty", "oversize", "canceled", "invalid request", "changed request", "mutated request", "missing measurement", "different measurement"} {
		t.Run(fault, func(t *testing.T) {
			o, h, _, session := offlineFixture(t)
			if fault == "missing measurement" || fault == "different measurement" {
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
			s.Image = applyImage{&localImage{h.machine, manifest}}
			slot := &handoffSlot{source: true, target: true}
			s.Slot = slot
			var captured release.HelperRequest
			savedChecks := 0
			host := applyHost{offlineHost: h, beforeSaved: func() error {
				savedChecks++
				switch fault {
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
			}}
			o.Owner, o.Backup = host, host
			transfer := &applyTransfer{slot: slot, records: r, fault: fault}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			flow := LocalUpdate{Offline: o, Transfer: transfer, Parser: applyParser{fault}, Encode: func(req release.HelperRequest) ([]byte, error) {
				if r.ready.Preparation == nil || r.ready.Operation != nil {
					t.Fatal("published dispatch before encoding")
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
				case "mutated request":
					req.Predecessor.LastQuitSHA256 = "other"
				}
				captured = req
				return json.Marshal(req)
			}}
			copy := *session
			cmd := ApplyCommand{Session: session, Source: before, Path: "/archive", Manifest: []byte(readyManifest)}
			got, err := flow.Apply(ctx, cmd)
			if fault != "none" {
				var failure *d.Failure
				calls, checks := 1, 1
				switch fault {
				case "missing measurement", "different measurement":
					if h.claims != 0 || h.saves != 0 || len(h.update.steps) != 0 {
						t.Fatal("incomplete source reached recovery")
					}
					calls, checks = 0, 0
				case "encode", "empty", "oversize", "canceled", "invalid request", "changed request", "mutated request":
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
				if got != nil || !errors.As(err, &failure) || !failure.Unknown || transfer.calls != calls || savedChecks != checks {
					t.Fatalf("got %+v, err %v, calls %d, saved checks %d", got, err, transfer.calls, savedChecks)
				}
			} else {
				if err != nil || got == nil || savedChecks != 1 {
					t.Fatalf("apply = %+v, %v; steps %v / %v", got, err, h.steps, h.update.steps)
				}
				if got.Operation != restart || got.Helper != (release.HelperSelfIdentity{PID: 47, ProcessStart: "helper"}) {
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
			cmd.Session = &copy
			if again, err := flow.Apply(t.Context(), cmd); err == nil || again != nil {
				t.Fatalf("replay = %+v, %v", again, err)
			}
			if len(h.steps) != steps || len(h.update.steps) != writes || transfer.calls != calls {
				t.Fatal("replay made an effect")
			}
		})
	}
}
