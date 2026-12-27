//go:build darwin || linux

package verification

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/preservation"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
)

// Target is the private, independently approved application that supplies
// both verification tools and the owned helper. Copies share revocation.
type Target struct{ state *targetState }
type targetState struct {
	helper            *HelperImage
	artifact          *heldArtifact
	closeOnce         sync.Once
	closeErr          error
	image             delivery.Image
	manifest          selection.Manifest
	parents           []unix.Stat_t
	tools             map[string]unix.Stat_t
	selected, refused atomic.Bool
}

var _ client.ImportImage = (*Target)(nil)

const (
	extractorEntry = verification.Resources + "/update-archive.py"
	verifierEntry  = verification.Resources + "/update-package.mjs"
	runtimeEntry   = verification.App + "/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron"
)

// TargetInput describes a separately approved package. The caller retains
// both handles through capture, and owns cleanup of the private directory.
// MetadataSHA256 is the digest of the exact external artifact.json bytes
// read by the trusted package attestation. It is not the application digest.
// Installed is the known source slot and must never supply the update tools.
type TargetInput struct {
	Application, Private                *os.File
	Artifact, Installed, MetadataSHA256 string
	Approved                            selection.Running
	Manifest                            []byte
}

// CaptureTarget copies the approved package before selecting any executable.
// Package-content attestation by trusted tooling remains a prerequisite.
func CaptureTarget(ctx context.Context, in TargetInput) (*Target, error) {
	return captureSupervised(ctx, in, extractorPin())
}

func captureSupervised(ctx context.Context, in TargetInput, extractor string) (*Target, error) {
	if ctx == nil || ctx.Err() != nil || in.Application == nil || in.Private == nil || !filepath.IsAbs(in.Installed) ||
		filepath.Clean(in.Installed) != in.Installed || filepath.Base(in.Installed) != verification.App {
		return nil, errFile
	}
	slot, err := os.Lstat(in.Installed)
	if err != nil || !slot.IsDir() {
		return nil, errFile
	}
	for _, root := range []*os.File{in.Application, in.Private} {
		if !filepath.IsAbs(root.Name()) || filepath.Clean(root.Name()) != root.Name() {
			return nil, errFile
		}
		for name := root.Name(); ; name = filepath.Dir(name) {
			info, err := os.Lstat(name)
			if err != nil || !info.IsDir() || os.SameFile(info, slot) {
				return nil, errFile
			}
			if name == "/" {
				break
			}
		}
	}
	raw := append([]byte(nil), in.Manifest...)
	m, ok := selection.ReadSupervised(raw, in.Approved, signature.Pinned())
	if !ok {
		return nil, errFile
	}
	artifact, err := holdArtifact(ctx, in.Artifact, m, in.MetadataSHA256)
	if err != nil {
		return nil, err
	}
	var target *Target
	check := func(ctx context.Context) error {
		now, err := os.Lstat(in.Installed)
		if err != nil || !os.SameFile(slot, now) || ctx.Err() != nil {
			return errChanged
		}
		return nil
	}
	err = preservation.CopyImage(ctx, in.Application, in.Private, in.Approved.Artifact, check, func(saved *os.File) error {
		if err := artifact.check(ctx); err != nil {
			return err
		}
		var err error
		target, err = captureTarget(ctx, saved.Name(), in.Installed, in.Approved, raw, extractor)
		if err != nil {
			return err
		}
		s := target.state.helper.state
		dir, err := saved.Stat()
		if err != nil || !os.SameFile(dir, s.dirs[0]) {
			return errChanged
		}
		parent, err := in.Private.Stat()
		if err != nil {
			return err
		}
		got, err := s.parent.file.Stat()
		if err != nil || !os.SameFile(got, parent) {
			return errChanged
		}
		return nil
	})
	if err == nil {
		err = artifact.check(ctx)
	}
	if err != nil {
		if target != nil {
			err = errors.Join(err, target.Close())
		}
		return nil, errors.Join(err, artifact.close())
	}
	target.state.artifact = artifact
	return target, nil
}

func captureTarget(ctx context.Context, app, installed string, approved selection.Running, rawManifest []byte, extractor string) (*Target, error) {
	m, ok := selection.ReadSupervised(rawManifest, approved, signature.Pinned())
	if !ok || m.TeamID != "" || !filepath.IsAbs(installed) || filepath.Clean(installed) != installed || filepath.Base(installed) != verification.App ||
		strings.ContainsRune(installed, 0) || app == installed || strings.HasPrefix(app, installed+"/") || strings.HasPrefix(installed, app+"/") {
		return nil, errFile
	}
	if !filepath.IsAbs(app) || filepath.Clean(app) != app || filepath.Base(app) != verification.App {
		return nil, errFile
	}
	t := &targetState{tools: make(map[string]unix.Stat_t)}
	if !t.ancestors(filepath.Dir(app), true) {
		return nil, errFile
	}
	helper, err := captureHelper(ctx, app, m, func(ctx context.Context, parent *folder, build release.Build) bool {
		running, err := (slot.Installed{}).Source(ctx, parent.file, build)
		return err == nil && running == approved
	})
	if err != nil {
		return nil, err
	}
	t.helper = helper
	state := helper.state
	// The embedded engine, verifier and archive tool must all belong to
	// this same build manifest. The unsigned extractor also has a compiled pin.
	data, err := document(state.parent.root, verification.Manifest, verification.MaxDocumentBytes)
	archive, script, declared := verification.ToolDigests(data)
	if err != nil || sum(data) != state.metadata || !declared || archive != extractor ||
		!t.tool(extractorEntry, true, archive) || !t.tool(verifierEntry, false, script) || !t.tool(runtimeEntry, true, "") ||
		!state.verify(ctx) || !t.sameTools() {
		return nil, errors.Join(errFile, err, helper.Close())
	}
	path := func(name string) string { return filepath.Join(state.parent.path, name) }
	image := delivery.Image{App: app, Slot: installed, Digest: approved.Artifact, Extractor: path(extractorEntry), Verifier: path(verifierEntry), Node: path(runtimeEntry)}
	t.image, t.manifest = image, m
	return &Target{state: t}, nil
}

// A system-owned sticky ancestor above the private directory is allowed.
// Sibling activity may alter its timestamps but never its ownership or mode.
func (t *targetState) ancestors(path string, initial bool) bool {
	for i := 0; ; i++ {
		var st unix.Stat_t
		if unix.Lstat(path, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR ||
			int(st.Uid) != os.Geteuid() && (i == 0 || st.Uid != 0) ||
			st.Mode&0022 != 0 && (i == 0 || st.Uid != 0 || st.Mode&unix.S_ISVTX == 0) {
			return false
		}
		if initial {
			t.parents = append(t.parents, st)
		} else {
			if i >= len(t.parents) {
				return false
			}
			old := t.parents[i]
			if st.Dev != old.Dev || st.Ino != old.Ino || st.Mode != old.Mode || st.Uid != old.Uid || st.Gid != old.Gid {
				return false
			}
		}
		if path == "/" {
			return len(t.parents) == i+1
		}
		path = filepath.Dir(path)
	}
}

// Pin each component, including the bundled runtime outside Resources.
// In particular an equal-content replacement must not qualify as the tool.
func (t *targetState) tool(name string, executable bool, expected string) bool {
	parent := t.helper.state.parent
	var path string
	for part := range strings.SplitSeq(name, "/") {
		path = filepath.Join(path, part)
		var st unix.Stat_t
		if unix.Fstatat(int(parent.file.Fd()), path, &st, unix.AT_SYMLINK_NOFOLLOW) != nil ||
			st.Mode&07022 != 0 || int(st.Uid) != os.Geteuid() {
			return false
		}
		if old, seen := t.tools[path]; seen && !untouched(old, st) {
			return false
		}
		t.tools[path] = st
		if path != name {
			if st.Mode&unix.S_IFMT != unix.S_IFDIR {
				return false
			}
			continue
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size == 0 || st.Nlink != 1 || executable && st.Mode&0100 == 0 {
			return false
		}
	}
	if expected == "" {
		return true
	}
	raw, err := document(parent.root, name, maxExtractorBytes)
	return err == nil && sum(raw) == expected
}

func (t *targetState) sameTools() bool {
	parent := t.helper.state.parent
	if !t.ancestors(parent.path, false) {
		return false
	}
	for name, then := range t.tools {
		var now unix.Stat_t
		if unix.Fstatat(int(parent.file.Fd()), name, &now, unix.AT_SYMLINK_NOFOLLOW) != nil || !untouched(then, now) {
			return false
		}
	}
	return true
}

// Image returns a value for the command, never the mutable selector.
func (t *Target) Image() delivery.Image {
	if t == nil || t.state == nil || t.state.refused.Load() {
		return delivery.Image{}
	}
	return t.state.image
}

// Approves binds the archive as well as the build and tool selection.
// A different zip of the same version was never authorized.
func (t *Target) Approves(ctx context.Context, image delivery.Image, manifest selection.Manifest) bool {
	return t != nil && t.state != nil && t.state.artifact != nil && image == t.state.image &&
		manifest == t.state.manifest && t.Recheck(ctx) == nil
}

// Retains checks the originally opened metadata and tool identities across
// each local write. Approves performs the full measurement before publication.
func (t *Target) Retains(ctx context.Context) bool {
	if t == nil || t.state == nil || ctx == nil || ctx.Err() != nil {
		return false
	}
	s := t.state
	h := s.helper.state
	select {
	case h.gate <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	defer func() { <-h.gate }()
	if s.refused.Load() || h.closed || h.failed || s.artifact == nil || !h.sameFile() || !s.sameTools() || s.artifact.check(ctx) != nil {
		s.refused.Store(true)
		return false
	}
	return !s.refused.Load() && ctx.Err() == nil
}

// Select acknowledges only this target's own tool paths and installation.
func (t *Target) Select(image delivery.Image) {
	if t == nil || t.state == nil {
		return
	}
	if image != t.state.image {
		t.state.refused.Store(true)
		return
	}
	t.state.selected.Store(true)
}

// WithExecutable is used by the one owned process through its final check.
func (t *Target) WithExecutable(ctx context.Context, target release.Build, fn func(string) error) error {
	if t == nil || t.state == nil || t.state.refused.Load() || fn == nil {
		return errFile
	}
	s := t.state
	err := s.helper.WithExecutable(ctx, target, func(path string) error {
		if s.refused.Load() || !s.sameTools() || s.artifact != nil && s.artifact.check(ctx) != nil {
			return errChanged
		}
		if err := fn(path); err != nil {
			return err
		}
		if !s.sameTools() || s.artifact != nil && s.artifact.check(ctx) != nil {
			return errChanged
		}
		return nil
	})
	if err != nil {
		s.refused.Store(true)
		return err
	}
	if s.refused.Load() {
		return errChanged
	}
	return nil
}

// Recheck validates the originally held image without launching anything.
func (t *Target) Recheck(ctx context.Context) error {
	if t == nil || t.state == nil {
		return errFile
	}
	return t.WithExecutable(ctx, t.state.helper.state.target, func(string) error { return nil })
}

func (t *Target) Tools(ctx context.Context) (Tools, error) {
	if t == nil || t.state == nil || !t.state.selected.Load() || ctx == nil || ctx.Err() != nil || t.state.refused.Load() {
		return Tools{}, errFile
	}
	pinned := *t
	image := pinned.state.image
	return Tools{Extractor: image.Extractor, Verifier: image.Verifier, Node: image.Node, Recheck: pinned.Recheck}, nil
}

func (t *Target) Close() error {
	if t == nil || t.state == nil {
		return errFile
	}
	t.state.refused.Store(true)
	s := t.state
	s.closeOnce.Do(func() {
		// Closing waits for the helper's gate. All artifact checks run
		// under the same gate and cannot reenter after that point.
		s.closeErr = s.helper.Close()
		if s.artifact != nil {
			s.closeErr = errors.Join(s.closeErr, s.artifact.close())
		}
	})
	return s.closeErr
}
