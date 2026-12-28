//go:build darwin || linux

package delivery

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	downloadapp "github.com/legrch/farol/apps/engine/modules/release/app/services/download"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	updaterapp "github.com/legrch/farol/apps/engine/modules/release/app/services/updater"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	d "github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	protocolnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
)

// This is the Go side of tests/fixtures/closed-update-parity.json: what
// Installation.Run does in each scenario. The old controller is the other side,
// tests/integration/closed-update-parity.test.mjs.
//
// What the doubles do not prove: the owners, the desktop, backup, closure, slot,
// records, extraction and helper process are serialized port observations. Only
// the request and the selected archive are real, read by the real decoder, stage
// and import. The request names the same builds in owner-beta versions. The
// seeded record names are refused here by a double of the vacancy check; the real
// one is checked against the same rows in infra/native/updater. Nothing here is
// native macOS evidence.
type parityFacts struct {
	Outcome  string    `json:"outcome"`
	Code     *string   `json:"code"`
	Slot     string    `json:"slot"`
	Closed   bool      `json:"closed"`
	Records  *[]string `json:"records"`
	Backup   bool      `json:"backup"`
	Launches int       `json:"launches"`
	Quits    int       `json:"quits"`
	Repeat   *bool     `json:"repeat"`
	Progress *bool     `json:"progress,omitempty"`
}

type parityRow struct {
	ID   string      `json:"id"`
	Seed []string    `json:"seed"`
	Go   parityFacts `json:"go"`
}

// The installed build. Its target is after, the one of readyManifest.
var paritySource = release.Build{Digest: strings.Repeat("d", 64), Version: before.Version, BuildID: strings.Repeat("e", 64)}

type parityHost struct {
	*bridgeHost
	records string
}

// paritySite is the home before the profile is claimed, over the same doubles.
type paritySite struct {
	host      parityHost
	at        *paritySlot
	archive   string
	manifest  selection.Manifest
	running   bool
	quits     int
	onPending func()
}

func (s *paritySite) Pending(context.Context) error {
	if replace := s.onPending; replace != nil {
		s.onPending = nil
		replace()
	}
	left, err := os.ReadDir(s.host.records)
	if err != nil || len(left) != 0 || s.host.pending != nil || s.host.update.ready != nil {
		return d.Refuse(d.OperationPending)
	}
	return nil
}

func (s *paritySite) Selected(ctx context.Context) error {
	if err := stage.New().CheckLocal(ctx, s.archive, download.Archive{Size: s.manifest.ArchiveSize, SHA256: s.manifest.ArchiveSha256}); err != nil {
		return errors.Join(d.Refuse(d.ArchiveChanged), err)
	}
	if s.at.holds != paritySource {
		return d.Refuse(d.SourceChanged)
	}
	return nil
}

func (s *paritySite) Desktop(context.Context) (*updater.QuitRequest, error) {
	if !s.running {
		return nil, nil
	}
	return &updater.QuitRequest{PromotionHeld: true, Desktop: s.host.closure().Desktop, StartedAt: "at", PreviousReceipt: "earlier"}, nil
}

func (s *paritySite) Quit(_ context.Context, _ time.Time, permit func() bool) (updater.Closure, error) {
	if !permit() {
		return updater.Closure{}, d.Refuse(d.PreflightExpired)
	}
	s.quits++
	s.running = false
	return s.host.closure(), nil
}

// parityRequest is the request file of a row.
func parityRequest(t *testing.T, id, text, archive string) ([]byte, string) {
	t.Helper()
	target, source := after.Version+"-owner.beta.1", paritySource.Version+"-owner.beta.1"
	if id == "target-not-newer" {
		target = source
	}
	text = strings.Replace(strings.ReplaceAll(text, after.Version, target), `"channel":"stable"`, `"channel":"owner-beta"`, 1)
	var m selection.Manifest
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatal(err)
	}
	request := map[string]any{
		"artifactFile": "/selection/artifact.json", "appPath": "/selection/Farol.app", "archivePath": archive, "recoveryParent": "/recovery", "manifest": json.RawMessage(text),
		"expected":       map[string]string{"version": m.Version, "buildVersion": m.BuildVersion, "buildId": m.BuildID, "sourceCommit": m.SourceCommit, "sourceTreeDigest": m.SourceTreeDigest, "artifactSha256": m.ArtifactSha256},
		"expectedSource": map[string]string{"digest": paritySource.Digest, "version": source, "buildId": paritySource.BuildID},
	}
	if id == "ready-named-for-replacement" {
		request["replaceReady"] = map[string]string{"recordSha256": sixtyFour, "buildId": sixtyFour}
	}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return raw, m.BuildID
}

func (h parityHost) CheckVacant(ctx context.Context, r, slot string) error {
	left, err := os.ReadDir(h.records)
	if err != nil || len(left) != 0 {
		return errDisk
	}
	return h.bridgeHost.CheckVacant(ctx, r, slot)
}

type paritySlot struct{ holds release.Build }

func (s *paritySlot) Holds(_ context.Context, path string, build release.Build) (bool, error) {
	if path == userSlot {
		return build == s.holds, nil
	}
	return build == after, nil
}

// parityArchives reads and compares the selected file with the real import, then
// answers with the handle the folder double expects.
type parityArchives struct {
	folder string
	host   *machine
}

func (a parityArchives) BringLocal(ctx context.Context, _, path string, archive download.Archive) (string, error) {
	if _, err := downloadapp.NewLocal(stage.New()).BringLocal(ctx, a.folder, path, archive); err != nil {
		return "", err
	}
	return at + "/handle", a.host.step("local")
}

type parityFresh struct {
	applyFresh
	manifest []byte
}

func (f parityFresh) ForOwner(repo.DeliveryOwner) repo.FreshOffers { return f }
func (f parityFresh) OfferNew(root string, value d.Ready, expected d.Intent) (string, error) {
	record, err := f.applyFresh.OfferNew(root, value, expected)
	if err == nil {
		f.records.ready.Manifest = f.manifest
	}
	return record, err
}

// parityHelper is the bridge's child with the faults of the table.
type parityHelper struct {
	*bridgeExchange
	at       *paritySlot
	id       string
	launches int
	relaunch bool
}

func (x *parityHelper) Exchange(ctx context.Context, input []byte, lease release.HelperIdentity, target release.Build, preflight func(context.Context) error, before func(context.Context, release.HelperSelfIdentity) error, confirm func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error)) error {
	var request release.HelperRequest
	if err := json.Unmarshal(input, &request); err != nil {
		return err
	}
	x.relaunch = request.Relaunch
	switch x.id {
	case "helper-ack-incomplete":
		x.bridgeExchange.fault = "missing ack"
	case "helper-refuses-before-effect":
		x.bridgeExchange.fault = "refused"
	}
	err := x.bridgeExchange.Exchange(ctx, input, lease, target, preflight, func(ctx context.Context, child release.HelperSelfIdentity) error {
		x.launches++
		return before(ctx, child)
	}, confirm)
	if x.id == "helper-channel-not-closed" {
		return errors.Join(errDisk, err)
	}
	return err
}

func (x *parityHelper) WaitClosed(_ context.Context, child release.HelperSelfIdentity) (client.ClosedExit, error) {
	code, phase := 0, `"verified"`
	switch x.id {
	case "helper-refuses-before-effect":
		code, phase = 70, `"refused", "error": "process_identity"`
	default:
		x.at.holds = after
		x.records.journal = &release.Journal{Operation: x.records.operation, Phase: "verified"}
		if x.id == "lost-reply-after-effect" {
			return client.ClosedExit{}, errDisk
		}
	}
	return client.ClosedExit{Helper: child, Code: &code, Output: []byte(`{"phase": ` + phase + `, "operationId": "` + name + `"}` + "\n")}, nil
}

func driveParity(t *testing.T, row parityRow) parityFacts {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	records, staged := filepath.Join(dir, "installed-updates"), filepath.Join(dir, "stage")
	must(os.Mkdir(records, 0o700))
	must(os.Mkdir(staged, 0o700))
	for _, entry := range row.Seed {
		must(os.WriteFile(filepath.Join(records, entry), []byte("original"), 0o600))
	}
	selected := []byte(strings.Repeat("archive ", 13))[:100]
	damaged := []byte(strings.Repeat("x", 100))
	archivePath := filepath.Join(dir, "candidate.zip")
	must(os.WriteFile(archivePath, selected, 0o600))
	write := func(data []byte) { must(os.WriteFile(archivePath, data, 0o600)) }
	text := strings.Replace(readyManifest, `"archiveSha256":"`+sixtyFour, `"archiveSha256":"`+fmt.Sprintf("%x", sha256.Sum256(selected)), 1)

	o, h, _, _ := offlineFixture(t)
	h.update.slot = paritySource
	base := &applyRecords{handoffRecords: &handoffRecords{settling: &h.update, valid: true}, host: h}
	op := release.Operation{ID: name, Source: paritySource, Target: after}
	kept := &bridgeRecords{applyRecords: base, operation: op}
	slot := &paritySlot{holds: paritySource}
	host := &bridgeHost{applyHost: applyHost{offlineHost: h, recoveryID: savedRecoveryID, profileDigest: savedProfileDigest, beforeSaved: func() error { return nil }}, source: paritySource}
	owner := parityHost{bridgeHost: host, records: records}
	o.Owner, o.Backup = owner, owner

	manifest, ok := selection.ReadPublished([]byte(text), o.Service.Pin)
	if !ok {
		t.Fatal("invalid manifest")
	}
	site := &paritySite{host: owner, at: slot, archive: archivePath, manifest: manifest, running: row.ID != "application-already-closed"}
	var restore func()
	switch row.ID {
	case "slot-already-target":
		slot.holds = after
	case "archive-digest-mismatch":
		write(damaged)
		restore = func() { write(selected) }
	case "archive-replaced-before-use":
		// After the first check, before the records are looked at.
		site.onPending = func() { write(damaged) }
		restore = func() { write(selected) }
	}

	parser := inputapp.NewRequests(inputnative.JSONDecoder{})
	binder := protocolapp.Binder{Parser: parser, Codec: protocolnative.JSONCodec{}}
	helper := &parityHelper{at: slot, id: row.ID}
	exchange := func() *bridgeExchange { return &bridgeExchange{host: host, binder: binder, records: kept} }
	helper.bridgeExchange = exchange()
	var accepted updater.Closure
	flow := func() LocalUpdate {
		s := h.machine.service()
		s.Folders, s.Processes, s.Packages = applyFolders{h}, h, applyPackages{h, base}
		s.Updates, s.Slot = kept, slot
		approved := applyImage{&localImage{h.machine, manifest}}
		s.Image, s.Approved = approved, approved
		fresh := parityFresh{applyFresh: applyFresh{localImportHost: localImportHost{h.machine}, records: base}, manifest: []byte(text)}
		s.Local, s.Fresh = parityArchives{folder: staged, host: h.machine}, fresh
		offline := o
		offline.Service, offline.Work = s, h.idle
		return LocalUpdate{Offline: offline, Parser: parser, Transfer: updaterapp.Transfer{Protocols: binder, Exchange: helper, Process: helper}, Encode: func(request release.HelperRequest) ([]byte, error) {
			if row.ID == "slot-changed-after-preparation" {
				slot.holds = release.Build{Digest: "another", Version: "0.5.36", BuildID: "another"}
			}
			if request.Predecessor != nil {
				accepted.Receipt = *request.Predecessor
			}
			return inputnative.EncodeClosed(request)
		}}
	}
	entered := Installation{Now: time.Now, WithOwner: func(ctx context.Context, _ *updater.ClosedCommand, prepare func(context.Context, client.ClosedSite) (time.Time, error), run func(context.Context, LocalUpdate) error) error {
		defer h.end()
		if err := site.Selected(ctx); err != nil {
			return err
		}
		if _, err := prepare(ctx, site); err != nil {
			return err
		}
		if site.running {
			return d.Refuse(d.ProfileBusy)
		}
		return run(ctx, flow())
	}}
	prepared := false
	invoke := func() (*ApplyResult, error) {
		raw, target := parityRequest(t, row.ID, text, archivePath)
		if _, err := inputnative.DecodeInstallation(raw, target); err != nil {
			return nil, err
		}
		return entered.Run(t.Context(), ApplyCommand{RecoveryID: savedRecoveryID, Session: updater.RequestClosedUpdate(), Source: paritySource, Path: archivePath, Manifest: []byte(text),
			Report: func(stage updater.Stage) { prepared = prepared || stage == updater.Prepared }})
	}

	got, err := invoke()
	facts := parityFacts{Outcome: "done", Closed: !site.running && !helper.relaunch, Backup: h.saves == 1, Launches: helper.launches, Quits: site.quits}
	if row.Go.Progress != nil {
		facts.Progress = &prepared
	}
	var failure *d.Failure
	if errors.As(err, &failure) {
		code := string(failure.Code)
		facts.Outcome, facts.Code = "refused", &code
		if failure.Unknown {
			facts.Outcome = "unknown"
		}
	}
	if (got != nil) != (facts.Outcome == "done") || h.held {
		t.Fatal("result without its outcome, or a claim left held", got, err, h.held)
	}
	switch slot.holds {
	case paritySource:
		facts.Slot = "source"
	case after:
		facts.Slot = "target"
	default:
		facts.Slot = "other"
	}
	left := []string{}
	entries, err := os.ReadDir(records)
	must(err)
	for _, entry := range entries {
		left = append(left, entry.Name())
	}
	if h.pending != nil {
		left = append(left, "download-pending.json")
	}
	if h.update.ready != nil {
		left = append(left, "ready.json")
	}
	slices.Sort(left)
	facts.Records = &left

	// A second invocation over what the first left, with the disturbance gone.
	if restore != nil {
		restore()
	}
	h.saves, h.verified, h.cleaned, h.bad = 0, 0, 0, ""
	host.events, host.onInventory, host.inventoryChanged = nil, nil, false
	if h.update.ready == nil {
		h.ready = nil
	}
	helper.bridgeExchange = exchange()
	helper.id = "replacement-succeeds"
	if row.ID == "slot-changed-after-preparation" {
		helper.id = row.ID
	}
	launched := helper.launches
	site.running, site.onPending = true, nil
	_, _ = invoke()
	repeat := helper.launches > launched
	facts.Repeat = &repeat
	return facts
}

func TestClosedUpdateParity(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/closed-update-parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct{ Rows []parityRow }
	if err := json.Unmarshal(raw, &table); err != nil || len(table.Rows) == 0 {
		t.Fatal("unreadable table", err)
	}
	for _, row := range table.Rows {
		t.Run(row.ID, func(t *testing.T) {
			got := driveParity(t, row)
			if got.Quits > 1 || got.Launches > 1 {
				t.Fatal("more than one signal or helper", got.Quits, got.Launches)
			}
			// The helper's own refusal is the only one that comes after the Quit.
			if got.Outcome == "refused" && *got.Code != string(settled.HelperRefused) && got.Quits+got.Launches != 0 {
				t.Fatal("a refused update asked the desktop or started a helper", got.Quits, got.Launches)
			}
			if !reflect.DeepEqual(got, row.Go) {
				actual, _ := json.Marshal(got)
				expected, _ := json.Marshal(row.Go)
				t.Fatalf("facts differ\n got  %s\n want %s", actual, expected)
			}
		})
	}
}
