package delivery

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

type pinnedArchive struct{ m *machine }

func (a pinnedArchive) Unchanged() bool {
	if a.m.fails["after discard"] != nil && slices.Contains(a.m.steps, "remove package") {
		return false
	}
	return a.m.step("archive unchanged") == nil
}
func TestLocalImportLosesArchiveDuringDiscard(t *testing.T) {
	m, s, start := localImportMachine()
	m.fails["after discard"] = errDisk
	got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
	if got != nil || err == nil || m.pending == nil || m.ready == nil || !slices.Contains(m.steps, "remove package") || slices.Contains(m.steps, "settle") {
		t.Fatal(got, err, m.steps)
	}
}
func (a pinnedArchive) Close() { _ = a.m.step("close archive") }
func (u unpacked) PinArchive(context.Context) (client.ArchivePin, error) {
	if err := u.machine.step("pin archive"); err != nil {
		return nil, err
	}
	return pinnedArchive{u.machine}, nil
}

func TestImportLosesArchiveBeforePublication(t *testing.T) {
	for _, step := range []string{"pin archive", "archive unchanged"} {
		t.Run(step, func(t *testing.T) {
			m, s, start := localImportMachine()
			m.fails[step] = errDisk
			got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
			if got != nil || err == nil || m.pending == nil || m.ready != nil || !slices.Contains(m.steps, step) || slices.Contains(m.steps, "offer") || slices.Contains(m.steps, "remove package") {
				t.Fatalf("got %+v err %v steps %v", got, err, m.steps)
			}
		})
	}
}

type localImportHost struct{ *machine }

func (h localImportHost) BringLocal(_ context.Context, folder, path string, archive download.Archive) (string, error) {
	if folder != at || path != "/archive" || archive.Size != 100 || archive.SHA256 != sixtyFour {
		return "", errDisk
	}
	if h.during != nil {
		h.during()
	}
	return at + "/handle", h.step("local")
}

func (h localImportHost) ForOwner(repo.DeliveryOwner) repo.FreshOffers { return h }
func (h localImportHost) ReserveNew(root string, next delivery.Intent) error {
	f := *next.Folder
	if f.Identity == nil {
		if h.pending != nil {
			return errDisk
		}
	} else {
		if f.Step == delivery.Verifying {
			f.Step = delivery.Downloading
		} else {
			f.Identity = nil
		}
		prior := next
		prior.Folder = &f
		if !reflect.DeepEqual(h.pending, &prior) {
			return errDisk
		}
	}
	return h.Begin(root, next)
}
func (h localImportHost) OwnedDigest(_ string, expected delivery.Intent) string {
	if reflect.DeepEqual(h.pending, &expected) && h.ready == nil {
		return expected.BuildID
	}
	return ""
}

func (h localImportHost) OfferNew(root string, value delivery.Ready, expected delivery.Intent) (string, error) {
	if h.ready != nil {
		_ = h.step("offer")
		return "", errDisk
	}
	if !reflect.DeepEqual(h.pending, &expected) {
		return "", errDisk
	}
	return h.Offer(root, value)
}

func (h localImportHost) SettleNew(root string, expected delivery.Intent, record string, _ repo.DeliveryOwner) error {
	if !reflect.DeepEqual(h.pending, &expected) || (record != "the offer" && !(record == "" && h.ready == nil)) {
		return errDisk
	}
	return h.Settle(root)
}

func TestImportDoesNotConsumeAnotherIntent(t *testing.T) {
	for _, step := range []string{"local", "pin archive", "remove package"} {
		t.Run(step, func(t *testing.T) {
			m, s, start := localImportMachine()
			m.replaceAt = step
			got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
			if got != nil || err == nil || m.pending == nil || m.pending.BuildID != "replacement" || (m.ready != nil) != (step == "remove package") || slices.Contains(m.steps, "settle") {
				t.Fatalf("got %+v err %v steps %v", got, err, m.steps)
			}
		})
	}
}

type localImage struct {
	*machine
	expected selection.Manifest
}

func (h *localImage) Image() delivery.Image { return delivery.Image{Slot: userSlot} }
func (h *localImage) Approves(ctx context.Context, image delivery.Image, m selection.Manifest) bool {
	return ctx.Err() == nil && image == (delivery.Image{Slot: userSlot}) && m == h.expected
}

func (h *localImage) Retains(context.Context) bool {
	for _, step := range []string{"offer", "remove package", "settle"} {
		if h.fails["lost after "+step] != nil && slices.Contains(h.steps, step) {
			return false
		}
	}
	return true
}
func TestImportLosesTargetDuringPublication(t *testing.T) {
	for _, step := range []string{"offer", "remove package", "settle"} {
		t.Run(step, func(t *testing.T) {
			m, s, start := localImportMachine()
			m.fails["lost after "+step] = errDisk
			got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
			want := delivery.StagingUnknown
			if step == "offer" {
				want = delivery.ReadyUnknown
			}
			var failure *delivery.Failure
			if got != nil || !errors.As(err, &failure) || !failure.Unknown || failure.Code != want ||
				m.ready == nil || (m.pending == nil) != (step == "settle") || !slices.Contains(m.steps, step) {
				t.Fatal(got, err, m.steps, m.ready, m.pending)
			}
		})
	}
}

func TestImportRequiresTheExactApprovedArchive(t *testing.T) {
	for _, change := range []string{"desktop", "archive", "image", "during"} {
		t.Run(change, func(t *testing.T) {
			m, s, start := localImportMachine()
			target := s.approved.(*localImage)
			switch change {
			case "desktop":
				s.approved = nil
			case "archive":
				target.expected.ArchiveSha256 = strings.Repeat("b", 64)
			case "image":
				start.Source.Image.Node = "/other"
			case "during":
				m.during = func() { target.expected.ArchiveSize++ }
			}
			got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
			if got != nil || err == nil || m.ready != nil || (m.pending != nil) != (change == "during") || (change != "during" && len(m.steps) != 0) {
				t.Fatal(got, err, m.pending, m.ready, m.steps)
			}
		})
	}
}

// The package that is approved is the one whose tools are selected, whatever
// image the composition named beside it.
func TestALocalServiceSelectsTheImageItWasApprovedWith(t *testing.T) {
	m, s, _ := localImportMachine()
	other := s.Dependencies
	other.Image = m
	local := NewLocal(other, s.approved)
	if local.Image != client.DeliveryImage(s.approved) || local.approved != s.approved {
		t.Fatal("another image", local.Image, local.approved)
	}
	if New(other).approved != nil {
		t.Fatal("a service without a local update approves a package")
	}
}

func localImportMachine() (*machine, *Service, SettleCommand) {
	m := newMachine()
	m.update.slot = before
	s := m.service()
	h := localImportHost{m}
	s.Local, s.Fresh = h, h
	manifest, _ := selection.ReadPublished([]byte(readyManifest), s.Pin)
	approved := &localImage{m, manifest}
	s = NewLocal(s.Dependencies, approved)
	return m, s, starting(before, &Source{Digest: before.Digest, Image: delivery.Image{Slot: userSlot}})
}

func TestLocalImportKeepsAnotherIntentAfterFailedTransfer(t *testing.T) {
	m, s, start := localImportMachine()
	m.replaceAt = "local"
	m.fails["local"] = download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
	if got != nil || err == nil || m.pending == nil || m.pending.BuildID != "replacement" || slices.Contains(m.steps, "settle") {
		t.Fatal(got, err, m.steps)
	}
}

func TestLocalImportStagesAndOffers(t *testing.T) {
	m, s, start := localImportMachine()
	got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
	if err != nil || got == nil || got.Record != "the offer" {
		t.Fatalf("result %+v, error %v", got, err)
	}
	m.took(t, "begin downloading", "make", "begin downloading made", "local", "begin verifying made", "select", "open /download-"+name, "pin archive", "archive unchanged", "offer", "archive unchanged", "remove package", "archive unchanged", "settle", "archive unchanged", "close archive")
	if m.ready == nil || m.ready.Handle != at+"/handle" || m.pending != nil {
		t.Fatalf("ready %+v pending %+v", m.ready, m.pending)
	}
}

type observingPackages struct {
	*machine
	folder, handle string
	manifest       selection.Manifest
}

func (p *observingPackages) Open(ctx context.Context, folder, handle string, manifest selection.Manifest) (string, client.PackageExtraction, error) {
	p.folder, p.handle, p.manifest = folder, handle, manifest
	return p.machine.Open(ctx, folder, handle, manifest)
}

func TestImportResultMatchesPublishedOffer(t *testing.T) {
	m, s, start := localImportMachine()
	manifest := []byte(readyManifest)
	got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: manifest})
	if err != nil || got == nil || m.ready == nil {
		t.Fatalf("result %+v, error %v, ready %+v", got, err, m.ready)
	}
	if got.Record != "the offer" || got.ID != m.ready.ID || got.Handle != m.ready.Handle || got.Manifest != m.ready.Manifest {
		t.Fatalf("result %+v does not match ready %+v", got, m.ready)
	}
	want := got.Manifest
	clear(manifest)
	m.ready.Manifest.Version = "changed"
	if got.Manifest != want {
		t.Fatal("result manifest changed with input or ready")
	}
	packages := &observingPackages{machine: m}
	s.Packages = packages
	verified, err := s.Verify(t.Context(), VerifyCommand{Root: start.Root, ID: got.ID, Handle: got.Handle, Manifest: got.Manifest, Image: start.Source.Image})
	if err != nil || verified == nil {
		t.Fatalf("verify result %+v, error %v", verified, err)
	}
	if packages.folder != folder(start.Root, got.ID) || packages.handle != got.Handle || packages.manifest != got.Manifest {
		t.Fatalf("verify opened folder %q handle %q manifest %+v", packages.folder, packages.handle, packages.manifest)
	}
}

func TestImportResultAbsentOnFailedSettlement(t *testing.T) {
	m, s, start := localImportMachine()
	m.fails["settle"] = errDisk
	got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
	if got != nil || err == nil || m.ready == nil {
		t.Fatalf("result %+v, error %v, ready %+v", got, err, m.ready)
	}
}

func TestLocalImportRejectsBeforeBringing(t *testing.T) {
	for label, change := range map[string]func(*machine, *SettleCommand, *[]byte){
		"retired repository": func(_ *machine, _ *SettleCommand, b *[]byte) {
			*b = []byte(strings.Replace(readyManifest, "legrch/farol", "legrch/farol-releases", 1))
		},
		"invalid manifest": func(_ *machine, _ *SettleCommand, b *[]byte) { *b = []byte("{}") },
		"older build": func(_ *machine, _ *SettleCommand, b *[]byte) {
			*b = []byte(strings.Replace(readyManifest, `"version":"0.5.35"`, `"version":"0.5.33"`, 1))
		},
		"pending":           func(m *machine, _ *SettleCommand, _ *[]byte) { m.pending = &delivery.Intent{} },
		"existing ready":    func(m *machine, _ *SettleCommand, _ *[]byte) { m.ready = &delivery.Ready{} },
		"mismatched source": func(_ *machine, c *SettleCommand, _ *[]byte) { c.Source.Digest = "other" },
	} {
		t.Run(label, func(t *testing.T) {
			m, s, start := localImportMachine()
			manifest := []byte(readyManifest)
			change(m, &start, &manifest)
			got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: manifest})
			if err == nil || got != nil || slices.Contains(m.steps, "local") || slices.Contains(m.steps, "offer") {
				t.Fatalf("result %+v error %v steps %v", got, err, m.steps)
			}
		})
	}
}

func TestLocalImportUnknownKeepsPending(t *testing.T) {
	m, s, start := localImportMachine()
	m.fails["local"] = download.Uncertain(download.ReasonCleanup)
	got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
	if err == nil || got != nil || m.pending == nil || slices.Contains(m.steps, "offer") {
		t.Fatalf("result %+v error %v pending %+v steps %v", got, err, m.pending, m.steps)
	}
}

func TestLocalImportDoesNotOverwriteAnOfferAppearingDuringImport(t *testing.T) {
	m, s, start := localImportMachine()
	other := &delivery.Ready{Handle: "/other"}
	m.during = func() { m.ready = other }
	got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
	if err == nil || got != nil || m.ready != other || slices.Contains(m.steps, "offer") {
		t.Fatalf("result %+v error %v ready %+v steps %v", got, err, m.ready, m.steps)
	}
}

func TestLocalImportUnknownIsReconciledByFreshOwner(t *testing.T) {
	// Ended is a boolean port: a live producer and an unknown observation both
	// supply false. The double cannot establish which underlying state occurred.
	for _, scenario := range []string{"live", "unknown", "gone"} {
		t.Run(scenario, func(t *testing.T) {
			m, s, start := localImportMachine()
			m.fails["local"] = download.Uncertain(download.ReasonCleanup)
			got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
			if got != nil || err == nil || m.pending == nil || m.ready != nil {
				t.Fatalf("import: %+v %v, pending=%+v ready=%+v", got, err, m.pending, m.ready)
			}
			prior := len(m.steps)
			m.alive = scenario != "gone"
			fresh := m.service()
			settled, err := fresh.Settle(t.Context(), start)
			if scenario == "gone" {
				if err != nil || settled == nil || settled.Outcome != Interrupted || m.pending != nil {
					t.Fatalf("gone: %+v %v, pending=%+v", settled, err, m.pending)
				}
				if !slices.Contains(m.steps[prior:], "interrupted") {
					t.Fatalf("interruption not recorded: %v", m.steps[prior:])
				}
			} else {
				if settled != nil || err == nil || m.pending == nil {
					t.Fatalf("unconfirmed: %+v %v, pending=%+v", settled, err, m.pending)
				}
				fails(t, err, delivery.StagingUnknown, true)
			}
			if m.ready != nil || slices.Contains(m.steps[prior:], "local") || slices.Contains(m.steps[prior:], "offer") || slices.Contains(m.steps[prior:], "bring") || slices.Contains(m.steps[prior:], "select") {
				t.Fatalf("unexpected new effect: ready=%+v steps=%v", m.ready, m.steps[prior:])
			}
		})
	}
}
