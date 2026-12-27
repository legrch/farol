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
// What the doubles do not prove: the owners, backup, closure, slot, records,
// extraction and helper process are serialized port observations. Only the
// selected archive is a real file, read by the real stage and import. The
// seeded record names are refused here by a double of CheckVacant; the real one
// is checked against the same rows in infra/native/updater. Nothing here is
// native macOS evidence. The closed apply has no port that quits or starts an
// application, so its Quit count is zero by construction.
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
	if x.id == "helper-ack-incomplete" {
		x.bridgeExchange.fault = "missing ack"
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
		code, phase = 70, `"failed", "error": "PRECONDITION"`
	default:
		x.at.holds = after
		x.records.journal = &release.Journal{Operation: x.records.operation, Phase: "verified"}
		if x.id == "lost-reply-after-effect" {
			return client.ClosedExit{}, errDisk
		}
	}
	return client.ClosedExit{Helper: child, Code: &code, Output: []byte(`{"phase": ` + phase + `, "operationId": "` + name + `"}` + "\n")}, nil
}

// parityCode is the most specific delivery failure in the error.
func parityCode(err error) *string {
	var found []string
	var walk func(error)
	walk = func(err error) {
		if failure, ok := err.(*d.Failure); ok {
			found = append(found, string(failure.Code))
		}
		switch wrapped := err.(type) {
		case interface{ Unwrap() []error }:
			for _, inner := range wrapped.Unwrap() {
				walk(inner)
			}
		case interface{ Unwrap() error }:
			walk(wrapped.Unwrap())
		}
	}
	walk(err)
	if len(found) == 0 {
		return nil
	}
	for _, code := range found {
		if code != string(settled.PreparationUnknown) {
			return &code
		}
	}
	return &found[0]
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
	if row.ID == "target-not-newer" {
		text = strings.ReplaceAll(text, after.Version, paritySource.Version)
	}

	o, h, _, session := offlineFixture(t)
	h.update.slot = paritySource
	base := &applyRecords{handoffRecords: &handoffRecords{settling: &h.update, valid: true}, host: h}
	op := release.Operation{ID: name, Source: paritySource, Target: after}
	kept := &bridgeRecords{applyRecords: base, operation: op}
	slot := &paritySlot{holds: paritySource}
	host := &bridgeHost{applyHost: applyHost{offlineHost: h, recoveryID: savedRecoveryID, profileDigest: savedProfileDigest, beforeSaved: func() error { return nil }}, source: paritySource}
	owner := parityHost{bridgeHost: host, records: records}
	o.Owner, o.Backup = owner, owner

	var restore func()
	switch row.ID {
	case "slot-already-target":
		slot.holds = after
	case "archive-digest-mismatch":
		write(damaged)
		restore = func() { write(selected) }
	case "archive-replaced-before-use":
		// After the source was admitted, before the import opens the file.
		host.onInventory = func() { host.onInventory = nil; write(damaged) }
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
		manifest, ok := selection.ReadPublished([]byte(text), s.Pin)
		if !ok {
			t.Fatal("invalid manifest")
		}
		s.Image = applyImage{&localImage{h.machine, manifest}}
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
	entered := Installation{WithOwner: func(ctx context.Context, _ release.Build, _ string, _ []byte, run func(context.Context, LocalUpdate) error) error {
		return run(ctx, flow())
	}}
	invoke := func(session *updater.ClosedCommand) (*ApplyResult, error) {
		return entered.Run(t.Context(), ApplyCommand{RecoveryID: savedRecoveryID, Session: session, Source: paritySource, Path: archivePath, Manifest: []byte(text)})
	}
	live := row.ID == "live-predecessor"
	if live {
		session = updater.RequestClosedUpdate()
		session.Route(updater.EngineRunning)
	}

	got, err := invoke(session)
	facts := parityFacts{Outcome: "done", Code: parityCode(err), Closed: !live && !helper.relaunch, Backup: h.saves == 1, Launches: helper.launches}
	var failure *d.Failure
	switch {
	case errors.As(err, &failure) && failure.Unknown:
		facts.Outcome = "unknown"
	case err != nil:
		facts.Outcome = "refused"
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
	next := updater.RequestClosedUpdate()
	next.Route(updater.EngineAbsent)
	_, _ = invoke(next)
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
			if row.Go.Progress != nil {
				// Neither the command nor the local update takes an observer.
				// A new field here means the row's gap is to be judged again.
				var fields []string
				for _, of := range []reflect.Type{reflect.TypeFor[ApplyCommand](), reflect.TypeFor[LocalUpdate](), reflect.TypeFor[Installation]()} {
					for at := range of.NumField() {
						fields = append(fields, of.Field(at).Name)
					}
				}
				observed := !slices.Equal(fields, []string{"RecoveryID", "Session", "Source", "Path", "Manifest", "Offline", "Encode", "Parser", "Transfer", "WithOwner"})
				got.Progress = &observed
			}
			if !reflect.DeepEqual(got, row.Go) {
				actual, _ := json.Marshal(got)
				expected, _ := json.Marshal(row.Go)
				t.Fatalf("facts differ\n got  %s\n want %s", actual, expected)
			}
		})
	}
}
