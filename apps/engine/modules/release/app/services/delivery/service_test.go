package delivery

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

const (
	root = "/profile/installed-updates"
	name = "0123456789abcdef0123456789abcdef"
	at   = root + "/download-" + name
)

var (
	errDisk = errors.New("the disk said no")
	errFull = errors.New("the disk is full")
	made    = delivery.Identity{Device: "1", Inode: "2", Birth: "3"}
	newer   = selection.Manifest{BuildID: "build", ArchiveSize: 7, ArchiveSha256: "archive"}
	offered = &selection.Candidate{Manifest: newer, ArchiveAsset: selection.Asset{URL: "https://archive"}, Notes: "notes"}
)

// machine stands for everything outside the service. Every step it is asked for
// is written down, and one that fails holds is refused.
type machine struct {
	replaceAt string
	steps     []string
	fails     map[string]error

	search  selection.Result
	pending *delivery.Intent
	ready   *delivery.Ready
	folders map[string]repo.DeliveryFound
	alive   bool
	report  func(call int) lease.Report
	cleaned int
	// records is what is on disk of a publisher.
	records installdomain.SignedRecords
	pin     signature.Pin
	// update is what a start finds of a restart.
	update settling
	// during runs while the archive arrives.
	during func()
}

func newMachine() *machine {
	return &machine{fails: map[string]error{}, search: selection.Result{Candidate: offered}, folders: map[string]repo.DeliveryFound{}}
}

func (m *machine) service() *Service {
	return New(Dependencies{
		Search: m, Fresh: localImportHost{m}, Archives: m, Packages: m, Records: m, Updates: &m.update, Folders: m, Processes: m, Image: m, Slot: &m.update, Clock: m, ID: func() string { return name }, Pin: m.pin,
	})
}

// found is a service whose search found the release.
func (m *machine) found(t *testing.T) *Service {
	t.Helper()
	s := m.service()
	if _, err := s.Find(t.Context(), FindQuery{}); err != nil {
		t.Fatal(err)
	}
	m.steps = nil
	return s
}

func (m *machine) step(name string) error {
	m.steps = append(m.steps, name)
	if name == m.replaceAt {
		m.pending = &delivery.Intent{BuildID: "replacement"}
	}
	return m.fails[name]
}

func (m *machine) Newer(context.Context, selection.Installed, selection.Channel) selection.Result {
	return m.search
}

func (m *machine) Bring(ctx context.Context, folder, url string, archive download.Archive, received func(int64)) (string, error) {
	if folder != at || url != "https://archive" || archive != (download.Archive{Size: 7, SHA256: "archive"}) {
		return "", errDisk
	}
	if m.during != nil {
		m.during()
	}
	if received != nil {
		received(7)
	}
	if ctx.Err() != nil {
		return "", download.Refuse(selection.Interrupted, "")
	}
	return folder + "/handle", m.step("bring")
}

func (m *machine) GiveUp(_ context.Context, folder, handle string, _ download.Archive) error {
	return m.step("give up " + folder + " " + handle)
}

func (m *machine) Open(_ context.Context, folder, handle string, _ selection.Manifest) (string, client.PackageExtraction, error) {
	if err := m.step("open " + strings.TrimPrefix(folder, root)); err != nil {
		return "", nil, err
	}
	return "/unpacked/Farol.app", unpacked{machine: m}, nil
}

func (m *machine) CleanUp(context.Context, string) lease.Report {
	m.cleaned++
	if m.report != nil {
		return m.report(m.cleaned)
	}
	return m.whole()
}

// whole is a cleanup that saw every folder there is and kept nothing.
func (m *machine) whole() lease.Report {
	report := lease.Report{Root: &lease.Place{Path: root, Device: 1}, Scanned: []lease.Place{{Path: root, Device: 1}}}
	for folder := range m.folders {
		report.Scanned = append(report.Scanned, lease.Place{Path: root + "/" + folder, Device: 1, Inode: 2})
	}
	return report
}

type unpacked struct {
	client.PackageExtraction
	machine *machine
}

func (unpacked) SameBundle() bool { return true }

func (u unpacked) Remove() error { return u.machine.step("remove package") }

// Pending has its own failure while there is no record yet.
func (m *machine) Pending(string) (*delivery.Intent, error) {
	if m.pending == nil {
		return nil, m.fails["no pending"]
	}
	return m.pending, m.fails["pending"]
}

func (m *machine) Begin(_ string, intent delivery.Intent) error {
	step := "begin " + string(intent.Folder.Step)
	if intent.Folder.Identity != nil {
		step += " made"
	}
	if err := m.step(step); err != nil {
		return err
	}
	folder := *intent.Folder
	intent.Folder = &folder
	m.pending = &intent
	return nil
}

func (m *machine) Settle(string) error {
	if err := m.step("settle"); err != nil {
		return err
	}
	m.pending = nil
	return nil
}

func (m *machine) InterruptPending(string, delivery.Intent, int64, repo.DeliveryOwner, string, string) error {
	return m.step("interrupted")
}

func (m *machine) Offer(_ string, ready delivery.Ready) (string, error) {
	if err := m.step("offer"); err != nil {
		return "", err
	}
	m.ready = &ready
	return "the offer", nil
}

func (m *machine) Publisher(at string) installdomain.SignedRecords {
	if at != root && at != "/elsewhere" {
		return installdomain.SignedRecords{Publisher: installdomain.SignedFile{Present: true}}
	}
	return m.records
}

func (m *machine) Offered(string) bool { return m.ready != nil }

func (m *machine) FenceOwned(string, string, repo.DeliveryOwner) error { return m.step("fence") }

func (m *machine) NoRoom(err error) bool { return errors.Is(err, errFull) }

func (m *machine) Claim(string) (repo.DeliveryOwner, error) { return m, nil }
func (m *machine) Recover(context.Context, string, *lease.Place) (repo.DeliveryOwner, error) {
	return m, nil
}
func (*machine) Current(*lease.Place) bool { return true }
func (*machine) Whole() bool               { return true }
func (*machine) Release()                  {}

func (m *machine) Make(_, folder string) (delivery.Identity, error) {
	if err := m.step("make"); err != nil {
		return delivery.Identity{}, err
	}
	m.folders[folder] = repo.DeliveryFound{Identity: made, Private: true}
	return made, nil
}

func (m *machine) Look(_, folder string) (*repo.DeliveryFound, error) {
	if found, ok := m.folders[folder]; ok {
		return &found, m.fails["look"]
	}
	return nil, m.fails["look"]
}

func (m *machine) gone(step, folder string) error {
	if err := m.step(step); err != nil {
		return err
	}
	delete(m.folders, folder)
	return nil
}

func (m *machine) Drop(_, folder string) error { return m.gone("drop", folder) }

func (m *machine) Retire(_, folder string, is delivery.Identity) error {
	return m.goneIf("retire", folder, is)
}

func (m *machine) Remove(_, folder string, is delivery.Identity) error {
	return m.goneIf("remove", folder, is)
}

// goneIf compares the whole identity, as the disk does.
func (m *machine) goneIf(step, folder string, is delivery.Identity) error {
	if found, ok := m.folders[folder]; ok && found.Identity != is {
		return delivery.Uncertain(delivery.FolderChanged)
	}
	return m.gone(step, folder)
}

func (m *machine) Self(context.Context) (delivery.Producer, error) {
	return delivery.Producer{PID: 9, Start: "start"}, m.fails["self"]
}

func (m *machine) Ended(_ context.Context, pid, written int64) bool {
	return !m.alive && pid == m.pending.Folder.Producer.PID && written == m.pending.Written
}

func (m *machine) Gone(context.Context, int64) bool { return !m.alive }

func (m *machine) Booted() (int64, bool) { return m.update.booted, m.update.booted != 0 }

func (m *machine) Select(delivery.Image) { _ = m.step("select") }

func (m *machine) Milliseconds() (int64, bool) { return 1, true }

func (m *machine) took(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(m.steps, want) {
		t.Errorf("steps = %q, want %q", m.steps, want)
	}
}

// clean says that nothing of a download is left.
func (m *machine) clean(t *testing.T) {
	t.Helper()
	if m.pending != nil || len(m.folders) != 0 {
		t.Errorf("left: %+v, %v", m.pending, m.folders)
	}
}

func fails(t *testing.T, err error, code delivery.Code, unknown bool) {
	t.Helper()
	var failure *delivery.Failure
	if !errors.As(err, &failure) || failure.Code != code || failure.Unknown != unknown {
		t.Errorf("failure = %v, want %s, unknown %v", err, code, unknown)
	}
}

func TestFindKeepsOnlyTheLastRelease(t *testing.T) {
	m := newMachine()
	s := m.found(t)
	m.search = selection.Result{Refusal: selection.RateLimited, Reason: "http", RetryAt: 5}
	_, err := s.Find(t.Context(), FindQuery{})
	var failure *delivery.Failure
	if !errors.As(err, &failure) || *failure != (delivery.Failure{Code: "UPDATE_RATE_LIMITED", Reason: "http", RetryAt: 5}) {
		t.Fatalf("%+v", err)
	}
	// What an earlier search found is not downloaded after a later one failed.
	_, err = s.Download(t.Context(), DownloadCommand{Root: root, BuildID: "build"})
	fails(t, err, delivery.CandidateMissing, false)
	m.took(t)
}

// signedRecords is what a signed copy of version 1.0.0 leaves in the profile.
func signedRecords(slot string) installdomain.SignedRecords {
	place, by := `"slot":"`+slot+`","userData":"/profile",`, `"teamId":"TESTTEAM00","bundleId":"io.github.legrch.farol"`
	build, digest := `"version":"1.0.0","buildVersion":"100"`, strings.Repeat("a", 64)
	file := func(text string) installdomain.SignedFile {
		return installdomain.SignedFile{Present: true, Data: []byte(text)}
	}
	return installdomain.SignedRecords{
		Baseline: file(`{"schema":"farol.adopted-baseline/2",` + place + build + `,"buildId":"` + digest + `","sourceCommit":"` + digest[:40] +
			`","sourceTreeDigest":"` + digest + `","artifactSha256":"` + digest + `","publisher":{` + by + `},"adoptedAt":""}`),
		Publisher: file(`{"schema":"farol.publisher/1",` + place + by + `,` + build + `}`),
	}
}

// A package that may not follow is refused before anything is written, asked of
// the network or started.
func TestAPackageThatMayNotFollowIsNotTouched(t *testing.T) {
	const slot = "/Applications/Farol.app"
	signed := newer
	signed.TeamID, signed.Version, signed.BuildVersion = "TESTTEAM00", "1.0.1", "101"
	passed := signed
	passed.BuildVersion = "100"
	pin := signature.Of("TESTTEAM00")
	unread := installdomain.SignedFile{Present: true}
	older := installdomain.SignedFile{Present: true, Data: []byte(`{"schema":"farol.adopted-baseline/1"}`)}
	for name, row := range map[string]struct {
		pin      signature.Pin
		records  installdomain.SignedRecords
		slot     string
		root     string
		manifest selection.Manifest
		reason   installdomain.SignedRefusal
	}{
		"signed, and nobody is pinned":   {manifest: signed, slot: slot, reason: installdomain.PublisherUnpinned},
		"unsigned after a signed one":    {records: signedRecords(slot), manifest: newer, slot: slot, reason: installdomain.PublisherLost},
		"unsigned in a signed build":     {pin: pin, records: signedRecords(slot), manifest: newer, slot: slot, reason: installdomain.PublisherLost},
		"no newer one":                   {pin: pin, records: signedRecords(slot), manifest: passed, slot: slot, reason: installdomain.PublisherPassed},
		"another slot":                   {pin: pin, records: signedRecords("/Applications/Other.app"), manifest: signed, slot: slot, reason: installdomain.PublisherUnconfirmed},
		"nobody says where the slot is":  {pin: pin, records: signedRecords(slot), manifest: signed, reason: installdomain.PublisherUnconfirmed},
		"nobody says whose profile":      {pin: pin, manifest: signed, slot: slot, root: "/elsewhere", reason: installdomain.PublisherUnconfirmed},
		"that, and an older baseline":    {pin: pin, records: installdomain.SignedRecords{Baseline: older}, manifest: signed, slot: slot, root: "/elsewhere", reason: installdomain.PublisherUnconfirmed},
		"a publisher that is not read":   {records: installdomain.SignedRecords{Publisher: unread}, manifest: newer, slot: slot, reason: installdomain.PublisherLost},
		"signed, a baseline not read":    {pin: pin, records: installdomain.SignedRecords{Baseline: unread}, manifest: signed, slot: slot, reason: installdomain.PublisherUnconfirmed},
		"unsigned, a baseline not read":  {records: installdomain.SignedRecords{Baseline: unread}, manifest: newer, slot: slot},
		"a newer one of the publisher":   {pin: pin, records: signedRecords(slot), manifest: signed, slot: slot},
		"the first one, with no records": {pin: pin, manifest: signed, slot: slot},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine()
			m.pin, m.records = row.pin, row.records
			chosen := *offered
			chosen.Manifest = row.manifest
			m.search = selection.Result{Candidate: &chosen}
			s := m.found(t)
			image, in := delivery.Image{Slot: row.slot}, root
			if row.root != "" {
				in = row.root
			}
			_, downloaded := s.Download(t.Context(), DownloadCommand{Root: in, BuildID: newer.BuildID, Image: image})
			if row.reason == "" {
				if downloaded != nil {
					t.Fatal(downloaded)
				}
			} else {
				m.took(t)
			}
			m.steps, m.ready = nil, nil
			_, verified := m.service().Verify(t.Context(), VerifyCommand{Root: in, Handle: "handle", Manifest: row.manifest, Image: image})
			if row.reason == "" {
				if verified != nil {
					t.Fatal(verified)
				}
				return
			}
			m.took(t)
			for _, err := range []error{downloaded, verified} {
				var failure *delivery.Failure
				if !errors.As(err, &failure) || *failure != (delivery.Failure{Code: delivery.PackageRefused, Reason: string(row.reason)}) {
					t.Errorf("%+v", err)
				}
			}
		})
	}
}

// A signed copy may take the profile over while the archive comes in.
func TestThePackageIsNotOpenedAfterTheRecordsChanged(t *testing.T) {
	const slot = "/Applications/Farol.app"
	m := newMachine()
	m.during = func() { m.records = signedRecords(slot) }
	s := m.found(t)
	_, err := s.Download(t.Context(), DownloadCommand{Root: root, BuildID: newer.BuildID, Image: delivery.Image{Slot: slot}})
	var failure *delivery.Failure
	if !errors.As(err, &failure) || *failure != (delivery.Failure{Code: delivery.PackageRefused, Reason: string(installdomain.PublisherLost)}) {
		t.Errorf("%+v", err)
	}
	if slices.ContainsFunc(m.steps, func(step string) bool { return strings.HasPrefix(step, "open ") || step == "select" || step == "offer" }) || s.opened != nil || m.ready != nil {
		t.Errorf("it was opened: %q", m.steps)
	}
	m.clean(t)
}

func (m *machine) PendingRecord(root string) (*delivery.Intent, string, error) {
	v, e := m.Pending(root)
	if v == nil {
		return nil, "", e
	}
	return v, v.BuildID, e
}
func (m *machine) SettlePair(root, pending, ready string, owner repo.DeliveryOwner) error {
	if m.pending == nil || m.pending.BuildID != pending || owner == nil || m.update.record.Digest != ready {
		return errDisk
	}
	return m.Settle(root)
}

func (m *machine) GuardFolders(repo.DeliveryOwner, string, string) repo.PendingFolders { return m }
