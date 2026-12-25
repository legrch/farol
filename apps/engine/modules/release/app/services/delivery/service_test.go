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
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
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
	release = selection.Manifest{BuildID: "build", ArchiveSize: 7, ArchiveSha256: "archive"}
	offered = &selection.Candidate{Manifest: release, ArchiveAsset: selection.Asset{URL: "https://archive"}, Notes: "notes"}
)

// machine stands for everything outside the service. Every step it is asked for
// is written down, and one that fails holds is refused.
type machine struct {
	steps []string
	fails map[string]error

	search  selection.Result
	pending *delivery.Intent
	ready   *delivery.Ready
	folders map[string]repo.DeliveryFound
	alive   bool
	report  func(call int) lease.Report
	cleaned int
	// during runs while the archive arrives.
	during func()
}

func newMachine() *machine {
	return &machine{fails: map[string]error{}, search: selection.Result{Candidate: offered}, folders: map[string]repo.DeliveryFound{}}
}

func (m *machine) service() *Service {
	return New(Dependencies{
		Search: m, Archives: m, Packages: m, Records: m, Folders: m, Processes: m, Image: m, Clock: m, ID: func() string { return name },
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

func (m *machine) Interrupt(string, delivery.Intent, int64) error { return m.step("interrupted") }

func (m *machine) Offer(_ string, ready delivery.Ready) error {
	if err := m.step("offer"); err != nil {
		return err
	}
	m.ready = &ready
	return nil
}

func (m *machine) Offered(string) bool { return m.ready != nil }

func (m *machine) Fence(string, string) error { return m.step("fence") }

func (m *machine) NoRoom(err error) bool { return errors.Is(err, errFull) }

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
