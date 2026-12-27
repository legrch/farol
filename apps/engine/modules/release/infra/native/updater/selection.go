//go:build darwin || linux

package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"strconv"
	"sync/atomic"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// PackageFiles are borrowed from the host through the entire invocation.
// Only Selection comes from package attestation. The physical installation
// site, profile binding, scratch and recovery directories are independent.
type PackageFiles struct {
	Home, Location        string
	Binding               profile.Binding
	Private, Recovery     *os.File
	Application, Metadata *os.File
	Selection, RecoveryID string
}

// PackageLoan owns one invocation, including all copies and repeated Bind
// calls. The command creates it once when it takes the inherited files.
type PackageLoan struct{ state *packageState }
type packageState struct {
	files PackageFiles
	spent atomic.Bool
}

func NewPackageLoan(files PackageFiles) PackageLoan {
	return PackageLoan{state: &packageState{files: files}}
}

// Bind spends the selection before the first physical read. Even a failed
// read or a lost response leaves no second attempt on this invocation.
func (l PackageLoan) Bind(buildID string) func(context.Context, []byte, func(LocalPackage) error) error {
	return func(ctx context.Context, manifest []byte, run func(LocalPackage) error) error {
		if l.state == nil || !l.state.spent.CompareAndSwap(false, true) {
			return fail(true)
		}
		return l.state.files.withSelection(ctx, buildID, manifest, run)
	}
}

// withSelection labels a private duplicate of the original directory. It
// never reopens an application by a name from the record. The metadata name
// also has to match the open original before and after the complete call.
func (l PackageFiles) withSelection(ctx context.Context, buildID string, manifest []byte, run func(LocalPackage) error) (result error) {
	if ctx == nil || ctx.Err() != nil || run == nil || l.Application == nil || l.Metadata == nil || len(l.Selection) > input.MaxPackageSelection {
		return fail(false)
	}
	p, err := input.DecodePackageSelection([]byte(l.Selection), manifest, buildID)
	if err != nil {
		return fail(false)
	}
	n, err := unix.FcntlInt(l.Application.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return fail(false, err)
	}
	app := os.NewFile(uintptr(n), p.AppPath)
	entered := false
	defer func() { result = join(entered, result, app.Close()) }()
	original, ok := selectedFile(app, p.AppPath, p.AppIdentity, unix.S_IFDIR)
	if !ok {
		return fail(false)
	}
	metadata, ok := selectedFile(l.Metadata, p.ArtifactFile, p.ArtifactIdentity, unix.S_IFREG)
	if !ok || metadata.Nlink != 1 || metadata.Size < 1 || metadata.Size > verification.MaxDocumentBytes {
		return fail(false)
	}
	current := func() bool {
		if ctx.Err() != nil {
			return false
		}
		h := sha256.New()
		if _, err := io.CopyN(h, io.NewSectionReader(l.Metadata, 0, metadata.Size), metadata.Size); err != nil || hex.EncodeToString(h.Sum(nil)) != p.MetadataSHA256 {
			return false
		}
		same := func(f *os.File, path string, id release.HelperIdentity, kind uint32, first unix.Stat_t) bool {
			st, ok := selectedFile(f, path, id, kind)
			return ok && descriptor.Stable(st, first) && st.Gid == first.Gid
		}
		return same(l.Metadata, p.ArtifactFile, p.ArtifactIdentity, unix.S_IFREG, metadata) &&
			same(l.Application, p.AppPath, p.AppIdentity, unix.S_IFDIR, original) &&
			same(app, p.AppPath, p.AppIdentity, unix.S_IFDIR, original) && ctx.Err() == nil
	}
	if !current() {
		return fail(false)
	}
	entered = true
	err = run(LocalPackage{Home: l.Home, Location: l.Location, Binding: l.Binding, Private: l.Private, Recovery: l.Recovery, RecoveryID: l.RecoveryID,
		Application: app, Artifact: p.ArtifactFile, MetadataSHA256: p.MetadataSHA256, Approved: p.Approved})
	if !current() {
		return fail(true, err)
	}
	return err
}

func selectedFile(f *os.File, path string, id release.HelperIdentity, kind uint32) (unix.Stat_t, bool) {
	flags, accessErr := unix.FcntlInt(f.Fd(), unix.F_GETFL, 0)
	st, err := descriptor.Stat(int(f.Fd()))
	var named unix.Stat_t
	return st, accessErr == nil && flags&unix.O_ACCMODE == unix.O_RDONLY &&
		err == nil && uint32(st.Mode)&unix.S_IFMT == kind && st.Mode&07022 == 0 && int(st.Uid) == os.Geteuid() &&
		st.Dev != 0 && st.Ino != 0 && strconv.FormatUint(uint64(st.Dev), 10) == id.Device && strconv.FormatUint(uint64(st.Ino), 10) == id.Inode &&
		unix.Lstat(path, &named) == nil && descriptor.Stable(named, st) && named.Gid == st.Gid
}
