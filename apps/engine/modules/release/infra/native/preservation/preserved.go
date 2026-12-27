//go:build darwin || linux

package preservation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
	"github.com/legrch/farol/pkg/descriptor"
)

// Pair is a borrowed, single-owner verifier. A failed observation revokes
// all copies. Paths and digests are retained only for reporting.
type Pair struct{ state *savedPair }

type savedPair struct {
	request          Request
	pins             roots
	root, settings   string
	app, profile     savedTree
	identity, record unix.Stat_t
	sum              [32]byte
	busy, refused    atomic.Bool
}

type savedTree struct {
	name, digest string
	entries      []entry
}

func (p *Pair) Root() string {
	if p == nil || p.state == nil {
		return ""
	}
	return p.state.root
}
func (p *Pair) ProfileDigest() string {
	if p == nil || p.state == nil {
		return ""
	}
	return p.state.profile.digest
}
func (p *Pair) SettingsSHA256() string {
	if p == nil || p.state == nil {
		return ""
	}
	return p.state.settings
}

// Verify permits subsequent staging in the live profile. The original roots,
// closed predecessor, immutable pair and receipt still have to match.
func (p *Pair) Verify(ctx context.Context) error {
	return p.verify(ctx, verifyOriginal)
}

// VerifySaved checks the preserved pair after the source may have moved.
// It does not authorize or confirm installation.
func (p *Pair) VerifySaved(ctx context.Context) error {
	return p.verify(ctx, verifySaved)
}

// CheckInventory compares the saved metadata and exact receipt after a full
// verification. It neither observes live state nor hashes the trees again.
func (p *Pair) CheckInventory(ctx context.Context) error {
	return p.verify(ctx, inventoryOnly)
}

type verificationMode uint8

const (
	verifyOriginal verificationMode = iota
	verifySaved
	inventoryOnly
)

// HoldsRoot observes the captured wrapper's identity under its borrowed parent.
// The contents still require VerifySaved.
func (p *Pair) HoldsRoot(parent *os.File, name string) bool {
	if p == nil || p.state == nil {
		return false
	}
	s := p.state
	if s.refused.Load() || !s.busy.CompareAndSwap(false, true) {
		s.refused.Store(true)
		return false
	}
	defer s.busy.Store(false)
	if !s.holdsRoot(parent, name) {
		s.refused.Store(true)
		return false
	}
	return !s.refused.Load()
}

func (s *savedPair) holdsRoot(parent *os.File, name string) bool {
	if parent == nil || parent != s.request.Parent || name != filepath.Base(s.root) || parent.Name() != filepath.Dir(s.root) {
		return false
	}
	expected := s.pins[parent.Name()]
	fd := int(parent.Fd())
	held, err := descriptor.Stat(fd)
	var named, wrapper unix.Stat_t
	if err != nil || !capacityParent(held, expected) ||
		unix.Lstat(parent.Name(), &named) != nil || !capacityParent(named, expected) ||
		unix.Fstatat(fd, name, &wrapper, unix.AT_SYMLINK_NOFOLLOW) != nil || !stableInventory(wrapper, s.identity) {
		return false
	}
	return true
}

func (p *Pair) verify(ctx context.Context, mode verificationMode) error {
	if p == nil || p.state == nil {
		return errInventory
	}
	s := p.state
	if s.refused.Load() || !s.busy.CompareAndSwap(false, true) {
		s.refused.Store(true)
		return errInventory
	}
	defer s.busy.Store(false)
	var err error
	if mode == inventoryOnly {
		err = s.checkInventory(ctx)
	} else {
		err = s.verify(ctx, nil, mode == verifySaved)
	}
	if err != nil || s.refused.Load() {
		s.refused.Store(true)
		return errors.Join(errInventory, err)
	}
	return nil
}

func (s *savedPair) checkInventory(ctx context.Context) (err error) {
	parent, name := s.request.Parent, filepath.Base(s.root)
	if ctx == nil || !s.holdsRoot(parent, name) {
		return errInventory
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	wrapper, err := openDirectory(parent, name, s.root)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, wrapper.Close()) }()
	if err = s.checkReceipt(ctx, wrapper); err != nil {
		return err
	}
	if err = checkWrapperNames(wrapper); err != nil {
		return err
	}
	if err = s.compareSaved(ctx, wrapper); err != nil {
		return err
	}
	if !s.holdsRoot(parent, name) {
		return errInventory
	}
	return s.checkReceipt(ctx, wrapper)
}

func (s *savedPair) checkReceipt(ctx context.Context, wrapper *os.File) error {
	fd, name := int(s.request.Parent.Fd()), filepath.Base(s.root)
	held, ok := descriptor.Named(fd, name, int(wrapper.Fd()))
	if !ok || !stableInventory(held, s.identity) {
		return errInventory
	}
	frame := inventoryFrame{file: wrapper, parent: fd, name: name, stat: s.identity, stable: true}
	sum, err := readFile(ctx, []inventoryFrame{frame}, entry{path: receiptName, stat: s.record}, make([]byte, 4096), nil)
	if err != nil || sum != s.sum {
		return errors.Join(errInventory, err)
	}
	return ctx.Err()
}

func (s *savedPair) verify(ctx context.Context, original []sourceTree, savedOnly bool) (err error) {
	r := s.request
	if err = s.pins.observeMode(ctx, r, savedOnly); err != nil {
		return err
	}
	wrapper, err := openDirectory(r.Parent, filepath.Base(s.root), s.root)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, wrapper.Close()) }()
	check := func() error {
		if err := s.pins.checkMode(ctx, r, savedOnly); err != nil {
			return err
		}
		return s.checkReceipt(ctx, wrapper)
	}
	if err = check(); err != nil {
		return err
	}
	if err = checkWrapperNames(wrapper); err != nil {
		return err
	}
	saved := []savedTree{s.app, s.profile}
	for i, part := range saved {
		path := filepath.Join(s.root, part.name)
		if err := s.verifyTree(ctx, wrapper, part, path); err != nil {
			return err
		}
		if original != nil {
			got, err := original[i].transfer(ctx, nil)
			if err != nil || got != part.digest {
				return errors.Join(errInventory, err)
			}
		}
	}
	if original != nil {
		if err = (tree.Measurer{}).Measure(ctx, r.Application.Name(), r.Source.Digest); err != nil {
			return err
		}
	}
	if err = s.pins.observeMode(ctx, r, savedOnly); err != nil {
		return err
	}
	// The observation callback may have taken time. Compare all names again
	// after it, including earlier siblings in both saved trees.
	var liveBudget budget
	for _, src := range original {
		list, err := inventory(ctx, src.root, src.path, &liveBudget)
		if err != nil || !sameInventory(src.entries, list) {
			return errors.Join(errInventory, err)
		}
	}
	if err = s.compareSaved(ctx, wrapper); err != nil {
		return err
	}
	return check()
}

// Do not seal extra entries that appeared before the wrapper's final stat.
func checkWrapperNames(wrapper *os.File) error {
	names, err := wrapper.Readdirnames(4)
	slices.Sort(names)
	if err != nil || !slices.Equal(names, []string{appName, receiptName, profileName}) {
		return errInventory
	}
	return nil
}

func (s *savedPair) compareSaved(ctx context.Context, wrapper *os.File) error {
	var savedBudget budget
	for _, part := range []savedTree{s.app, s.profile} {
		path := filepath.Join(s.root, part.name)
		f, err := openDirectory(wrapper, part.name, path)
		if err != nil {
			return err
		}
		list, err := inventory(ctx, f, path, &savedBudget)
		err = errors.Join(err, f.Close())
		if err != nil || !sameInventory(part.entries, list) {
			return errors.Join(errInventory, err)
		}
	}
	return nil
}

func (s *savedPair) verifyTree(ctx context.Context, wrapper *os.File, part savedTree, path string) (err error) {
	f, err := openDirectory(wrapper, part.name, path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	got, err := fingerprint(ctx, f, path, part.entries)
	if err != nil || got != part.digest {
		return errors.Join(errInventory, err)
	}
	if part.name == appName {
		return tree.Held(ctx, wrapper, f, appName, s.request.Source.Digest, func(int, string, uint64) error { return nil })
	}
	return nil
}
