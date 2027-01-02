//go:build darwin || linux

package lifecycle

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"

	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	freshrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/fresh"
	"github.com/legrch/farol/pkg/profile"
)

// Production native storage and the actual Chat Service execute on the same
// physical root. The admitted turn is known NOT_DISPATCHED and explicitly ACKed;
// other cycles have an empty owner. No browser, provider, installed profile or
// subprocess is used. This does not qualify browser cleanup, fs power-loss,
// cross-process locking, boot receipt retention or exact backend-child exit.
// Each case owns a distinct fixture profile and one physical root throughout.
// An unexpected failure stops the aggregate before another case starts.
// There is no mutation retry and no replacement root. The fixtures are below the
// test's own temporary directory, which goes with the test.
func TestNativeChatRetirementAggregate(t *testing.T) {
	cases := []struct {
		name  string
		check func(*testing.T)
	}{
		{"known_clean_same_root_empty_successor", nativeKnownCleanSuccessor},
		{"close_is_not_qualified_retirement", nativeCloseWithoutProof},
		{"lost_retirement_ack_retains_publication_fence", nativeLostRetirementACK},
		{"qualified_claim_has_one_live_writer", nativeExclusiveClaim},
		{"qualified_proof_requires_same_physical_root", nativeWrongRoot},
		{"consumed_proof_cannot_open_later_retirement", nativeConsumedProof},
		{"prior_incarnation_tombstone_is_not_reusable", nativePriorIncarnation},
		{"incarnation_budget_preserves_tombstones", nativeTombstoneBudget},
	}
	for _, tc := range cases {
		if !t.Run(tc.name, tc.check) {
			t.Fatal("native qualification failed; stop aggregate and preserve the exact fixture evidence")
		}
	}
}

func nativeRetirementRoot(t *testing.T) Root {
	t.Helper()
	// Resolve the host's normal temporary parent BEFORE creation; never override
	// TMPDIR or chmod/repair a refused root. MkdirTemp creates our own 0700 child.
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil || !filepath.IsAbs(parent) {
		t.Fatalf("canonical temporary parent: %v", err)
	}
	path, err := os.MkdirTemp(parent, "farol-chat-native-retirement-")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("fixture_root=%s disposable=true", path)
	canonical, err := filepath.EvalSymlinks(path)
	var physical unix.Stat_t
	if err != nil || canonical != path || unix.Lstat(path, &physical) != nil || uint32(physical.Mode)&unix.S_IFMT != unix.S_IFDIR || uint32(physical.Mode)&07777 != 0700 || physical.Uid != uint32(os.Geteuid()) {
		t.Fatal("new fixture is not its exact private canonical root")
	}
	return Root{
		Path:      path,
		ProfileID: "fixture-" + filepath.Base(path),
		Device:    uint64(physical.Dev),
		Inode:     physical.Ino,
		OwnerUID:  physical.Uid,
	}
}

func nativeRetirementScope(root Root, generation string) journal.Scope {
	return journal.Scope{
		ProfileID:         root.ProfileID,
		BackendGeneration: generation,
	}
}

func nativeRetirementOwner(t *testing.T, root Root, scope journal.Scope, limits Limits) (*Repo, *lifecyclecap.Capability) {
	t.Helper()
	r, err := New(context.Background(), root, limits)
	if err != nil {
		t.Fatalf("native New: %v", err)
	}
	s, err := lifecyclecap.New(context.Background(), scope, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          r,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
	})
	if err != nil {
		t.Fatalf("actual owner OpenFresh: %v", err)
	}
	return r, s
}

func nativeKnownTerminalTurn(t *testing.T, s *lifecyclecap.Capability, scope journal.Scope) capabilityport.ReadTurn {
	t.Helper()
	b := turn.TurnBinding{
		ProfileID:         scope.ProfileID,
		BackendGeneration: scope.BackendGeneration,
		OwnerID:           "native-owner",
		SessionID:         "native-session",
		TaskID:            "native-task",
		TaskEpoch:         7,
		ParticipantID:     "native-participant",
		TurnID:            "turn-" + scope.BackendGeneration,
		OperationID:       "operation-" + scope.BackendGeneration,
		TurnGeneration:    1,
	}
	h, err := admitOn(s, context.Background(), b, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.WithCurrent(context.Background(), func(current *capabilityport.CurrentTurn) error {
		if current == nil || current.Binding != b || current.Persistence != capabilityport.Committed || current.Turn.Phase != turn.Admitted {
			t.Fatal("native known commit did not publish actual admission")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := freezeOn(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := withdrawOn(s, context.Background(), h); err != nil {
		t.Fatal("known cancellation and initiating-client ACK", err)
	}
	return h
}

func nativeKnownRetirement(t *testing.T, s *lifecyclecap.Capability) (repoport.CleanRetirement, journal.RetirementReceipt) {
	t.Helper()
	origin, err := retired(s, context.Background())
	if err != nil || origin == nil {
		t.Fatal("actual owner did not retire known-clean", err)
	}
	var proof journal.RetirementReceipt
	calls := 0
	if err := origin.WithRetirement(context.Background(), func(value *journal.RetirementReceipt) error {
		calls++
		if value == nil {
			t.Fatal("nil live-owner retirement proof")
		}
		proof = *value
		proof.Write = journal.CopyRetirement(value.Write)
		return nil
	}); err != nil || calls != 1 {
		t.Fatal("actual owner proof callback", err, calls)
	}
	return origin, proof
}

func nativeRetirementPublication(t *testing.T, root Root, limits Limits) (record, [32]byte) {
	t.Helper()
	var dir, claim, snapshot unix.Stat_t
	if unix.Lstat(root.Path, &dir) != nil || uint64(dir.Dev) != root.Device || dir.Ino != root.Inode || dir.Uid != root.OwnerUID || uint32(dir.Mode)&07777 != 0700 {
		t.Fatal("physical root binding changed")
	}
	for name, physical := range map[string]*unix.Stat_t{
		claimName:    &claim,
		snapshotName: &snapshot,
	} {
		if unix.Lstat(filepath.Join(root.Path, name), physical) != nil || uint32(physical.Mode)&unix.S_IFMT != unix.S_IFREG || uint32(physical.Mode)&07777 != 0600 || physical.Uid != root.OwnerUID || physical.Nlink != 1 {
			t.Fatal("native publication identity is not private and regular", name)
		}
	}
	if snapshot.Size <= 0 || snapshot.Size > int64(limits.Bytes) {
		t.Fatal("native publication exceeded accepted byte bound")
	}
	raw, err := os.ReadFile(filepath.Join(root.Path, snapshotName))
	if err != nil {
		t.Fatal(err)
	}
	value, err := decode(raw, limits)
	if err != nil || value.Root != root.identity() || value.Scope.ProfileID != root.ProfileID {
		t.Fatal("noncanonical or crossed native publication", err)
	}
	return value, sha256.Sum256(raw)
}

func nativeEmptySuccessor(t *testing.T, root Root, next journal.Scope, limits Limits, origin repoport.CleanRetirement) (*Repo, *lifecyclecap.Capability) {
	t.Helper()
	r, err := NewAfterRetirement(context.Background(), root, next, limits, origin)
	if err != nil {
		t.Fatalf("native qualified successor: %v", err)
	}
	s, err := lifecyclecap.New(context.Background(), next, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          r,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
	})
	if err != nil {
		t.Fatalf("actual fresh empty incarnation: %v", err)
	}
	value, _ := nativeRetirementPublication(t, root, limits)
	if value.Scope != next || value.Retirement != nil || len(value.Writes) != 0 {
		t.Fatal("retained history restored as new live admission")
	}
	return r, s
}

func nativeKnownCleanSuccessor(t *testing.T) {
	root := nativeRetirementRoot(t)
	limits := Limits{
		Bytes:   1024 * 1024,
		Records: 16,
	}
	first := nativeRetirementScope(root, "first")
	_, owner := nativeRetirementOwner(t, root, first, limits)
	initial, _ := nativeRetirementPublication(t, root, limits)
	if initial.Scope != first || initial.Retirement != nil || len(initial.Writes) != 0 {
		t.Fatal("initial journal was not empty")
	}
	h := nativeKnownTerminalTurn(t, owner, first)
	origin, proof := nativeKnownRetirement(t, owner)
	retired, hash := nativeRetirementPublication(t, root, limits)
	view := retired.Writes[1].Entry.After
	if view.Result.Code != "NOT_DISPATCHED" || view.Reserved || view.SendIntent || !retired.Writes[2].Entry.After.DeliveryAcknowledged {
		t.Fatal("fixture is not a known, acknowledged unreserved cancellation")
	}
	if hash != proof.PublicationDigest || retired.Retirement == nil || !journal.SameRetirement(journal.RetirementWrite(*retired.Retirement), proof.Write) || proof.Write.Root != root.identity() || proof.Write.PreviousRevision != 3 || proof.Write.Revision != 4 || len(proof.Write.Turns) != 1 || proof.Write.Turns[0].AcknowledgedRevision != 3 {
		t.Fatal("native known retirement lost exact publication/revision/ACK binding")
	}
	next := nativeRetirementScope(root, "second")
	_, freshOwner := nativeEmptySuccessor(t, root, next, limits, origin)
	pristine, _ := nativeRetirementPublication(t, root, limits)
	if len(pristine.Incarnations) != 2 || pristine.Incarnations[0] != first.BackendGeneration || pristine.Incarnations[1] != next.BackendGeneration {
		t.Fatal("predecessor incarnation tombstone lost")
	}
	if err := h.WithCurrent(context.Background(), func(value *capabilityport.CurrentTurn) error {
		if value != nil {
			t.Fatal("old handle became positive in fresh incarnation")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h2 := nativeKnownTerminalTurn(t, freshOwner, next)
	_, secondProof := nativeKnownRetirement(t, freshOwner)
	if h2.Binding().BackendGeneration == h.Binding().BackendGeneration {
		t.Fatal("new actual handle reused predecessor incarnation")
	}
	_, before := nativeRetirementPublication(t, root, limits)
	if r, err := New(context.Background(), root, limits); r != nil || !errors.Is(err, Refused) {
		t.Fatal("generic New bypassed retained claim", err)
	}
	_, after := nativeRetirementPublication(t, root, limits)
	if before != after || after != secondProof.PublicationDigest {
		t.Fatal("generic refusal changed known retirement")
	}
}

func nativeCloseWithoutProof(t *testing.T) {
	root := nativeRetirementRoot(t)
	limits := Limits{
		Bytes:   1024 * 1024,
		Records: 16,
	}
	r, _ := nativeRetirementOwner(t, root, nativeRetirementScope(root, "closed"), limits)
	_, before := nativeRetirementPublication(t, root, limits)
	if err := r.Close(); err != nil {
		t.Fatal("known lifetime close", err)
	}
	if reopened, err := New(context.Background(), root, limits); reopened != nil || !errors.Is(err, Refused) {
		t.Fatal("Close retired permanent claim", err)
	}
	value, after := nativeRetirementPublication(t, root, limits)
	if before != after || value.Retirement != nil {
		t.Fatal("Close fabricated retirement")
	}
}

// This seam drops ONLY the actual native retirement reply. It changes no native
// disk/lock state and implements no positive CleanRetirement origin. The actual
// Service must remain unknown even though the adapter published known bytes.
type nativeLostACKJournal struct {
	repository  *Repo
	publication *journal.RetirementReceipt
	retireCalls int
}

func (j *nativeLostACKJournal) OpenJournal(ctx context.Context, s journal.Scope) (*repoport.JournalHead, error) {
	return j.repository.OpenJournal(ctx, s)
}
func (j *nativeLostACKJournal) CommitJournal(ctx context.Context, w repoport.JournalWrite) (*repoport.JournalReceipt, error) {
	return j.repository.CommitJournal(ctx, w)
}
func (j *nativeLostACKJournal) RetireJournal(ctx context.Context, w journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	j.retireCalls++
	receipt, err := j.repository.RetireJournal(ctx, w)
	if err != nil {
		return nil, err
	}
	if receipt == nil {
		return nil, errors.New("native retirement supplied no receipt")
	}
	copy := *receipt
	copy.Write = journal.CopyRetirement(receipt.Write)
	j.publication = &copy
	return nil, errors.New("fixture lost native retirement ACK")
}

func nativeLostRetirementACK(t *testing.T) {
	root := nativeRetirementRoot(t)
	limits := Limits{
		Bytes:   1024 * 1024,
		Records: 16,
	}
	r, err := New(context.Background(), root, limits)
	if err != nil {
		t.Fatal(err)
	}
	records := &nativeLostACKJournal{repository: r}
	owner, err := lifecyclecap.New(context.Background(), nativeRetirementScope(root, "lost-ack"), lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          records,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := nativeKnownTerminalTurn(t, owner, nativeRetirementScope(root, "lost-ack"))
	if proof, err := retired(owner, context.Background()); proof != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("lost ACK minted a qualified live-owner proof", err)
	}
	value, before := nativeRetirementPublication(t, root, limits)
	if records.retireCalls != 1 || records.publication == nil || value.Retirement == nil || before != records.publication.PublicationDigest {
		t.Fatal("test did not exercise actual known native publication before ACK loss")
	}
	if err := h.WithCurrent(context.Background(), func(value *capabilityport.CurrentTurn) error {
		if value == nil || value.Persistence != capabilityport.UnknownCommit {
			t.Fatal("lost ACK became known absence or positive authority")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// No owner proof exists. Stored metadata and a raw repository receipt are not
	// a substitute; there is deliberately no fake proof port for this reopen.
	if next, err := NewAfterRetirement(context.Background(), root, nativeRetirementScope(root, "after-lost-ack"), limits, nil); next != nil || !errors.Is(err, Invalid) {
		t.Fatal("proof absence admitted a successor", err)
	}
	_, after := nativeRetirementPublication(t, root, limits)
	if after != before {
		t.Fatal("proof-absence refusal changed uncertainty fence")
	}
}

func nativeExclusiveClaim(t *testing.T) {
	root := nativeRetirementRoot(t)
	limits := Limits{
		Bytes:   1024 * 1024,
		Records: 16,
	}
	_, owner := nativeRetirementOwner(t, root, nativeRetirementScope(root, "lock-first"), limits)
	origin, _ := nativeKnownRetirement(t, owner)
	holder, err := NewAfterRetirement(context.Background(), root, nativeRetirementScope(root, "lock-holder"), limits, origin)
	if err != nil {
		t.Fatal(err)
	}
	_, before := nativeRetirementPublication(t, root, limits)
	// Independent constructor/open descriptor, same known origin, distinct next
	// scope. The held native claim must refuse it before any publication.
	if contender, err := NewAfterRetirement(context.Background(), root, nativeRetirementScope(root, "lock-contender"), limits, origin); contender != nil || !errors.Is(err, Refused) {
		t.Fatal("two qualified constructors acquired the same native claim", err)
	}
	_, after := nativeRetirementPublication(t, root, limits)
	if after != before {
		t.Fatal("claim refusal changed publication")
	}
	// Only the already-qualified holder is closed; the refused operation is never
	// retried and its alternate scope is never admitted.
	if err := holder.Close(); err != nil {
		t.Fatal("known holder descriptor close", err)
	}
}

func nativeWrongRoot(t *testing.T) {
	root := nativeRetirementRoot(t)
	limits := Limits{
		Bytes:   1024 * 1024,
		Records: 16,
	}
	_, owner := nativeRetirementOwner(t, root, nativeRetirementScope(root, "root-first"), limits)
	origin, proof := nativeKnownRetirement(t, owner)
	crossed := root
	crossed.Inode++
	if next, err := NewAfterRetirement(context.Background(), crossed, nativeRetirementScope(root, "root-next"), limits, origin); next != nil || !errors.Is(err, Refused) {
		t.Fatal("qualified proof admitted a crossed physical root", err)
	}
	_, after := nativeRetirementPublication(t, root, limits)
	if after != proof.PublicationDigest {
		t.Fatal("root mismatch changed original publication")
	}
}

func nativeConsumedProof(t *testing.T) {
	root := nativeRetirementRoot(t)
	limits := Limits{
		Bytes:   1024 * 1024,
		Records: 16,
	}
	_, owner := nativeRetirementOwner(t, root, nativeRetirementScope(root, "consume-first"), limits)
	origin, _ := nativeKnownRetirement(t, owner)
	_, next := nativeEmptySuccessor(t, root, nativeRetirementScope(root, "consume-second"), limits, origin)
	_, current := nativeKnownRetirement(t, next)
	if r, err := NewAfterRetirement(context.Background(), root, nativeRetirementScope(root, "consume-third"), limits, origin); r != nil || !errors.Is(err, Refused) {
		t.Fatal("consumed older proof admitted another incarnation", err)
	}
	_, after := nativeRetirementPublication(t, root, limits)
	if after != current.PublicationDigest {
		t.Fatal("stale-proof refusal changed latest retirement")
	}
}

func nativePriorIncarnation(t *testing.T) {
	root := nativeRetirementRoot(t)
	limits := Limits{
		Bytes:   1024 * 1024,
		Records: 16,
	}
	first := nativeRetirementScope(root, "reuse-first")
	_, owner := nativeRetirementOwner(t, root, first, limits)
	origin, _ := nativeKnownRetirement(t, owner)
	_, next := nativeEmptySuccessor(t, root, nativeRetirementScope(root, "reuse-second"), limits, origin)
	latestOrigin, current := nativeKnownRetirement(t, next)
	if r, err := NewAfterRetirement(context.Background(), root, first, limits, latestOrigin); r != nil || !errors.Is(err, Refused) {
		t.Fatal("prior incarnation tombstone was reused", err)
	}
	_, after := nativeRetirementPublication(t, root, limits)
	if after != current.PublicationDigest {
		t.Fatal("tombstone refusal changed latest publication")
	}
}

func nativeTombstoneBudget(t *testing.T) {
	root := nativeRetirementRoot(t)
	limits := Limits{
		Bytes:   1024 * 1024,
		Records: 3,
	}
	_, owner := nativeRetirementOwner(t, root, nativeRetirementScope(root, "budget-first"), limits)
	for _, generation := range []string{"budget-second", "budget-third"} {
		origin, _ := nativeKnownRetirement(t, owner)
		_, owner = nativeEmptySuccessor(t, root, nativeRetirementScope(root, generation), limits, origin)
	}
	origin, current := nativeKnownRetirement(t, owner)
	if r, err := NewAfterRetirement(context.Background(), root, nativeRetirementScope(root, "budget-fourth"), limits, origin); r != nil || !errors.Is(err, Refused) {
		t.Fatal("saturated tombstones were evicted", err)
	}
	value, after := nativeRetirementPublication(t, root, limits)
	if after != current.PublicationDigest || len(value.Incarnations) != 3 || value.Incarnations[0] != "budget-first" || value.Incarnations[2] != "budget-third" {
		t.Fatal("budget refusal lost retained incarnation fence")
	}
}

var orderLimits = Limits{
	Bytes:   1 << 20,
	Records: 64,
}

// rootEntries lists everything under a Chat root, so that a refusal can be held
// to have created nothing.
func rootEntries(t *testing.T, path string) []string {
	t.Helper()
	var names []string
	if err := filepath.WalkDir(path, func(p string, _ os.DirEntry, err error) error {
		names = append(names, p)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return names
}

// rootLock takes a flock on the Chat root itself, on an open file of its own as
// another process would, and answers with its release.
func rootLock(t *testing.T, path string, how int) (func(), bool) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if unix.Flock(int(f.Fd()), how|unix.LOCK_NB) != nil {
		_ = f.Close()
		return nil, false
	}
	return func() { _ = f.Close() }, true
}

func freshRoot(t *testing.T, path, profileID string) profile.Root {
	t.Helper()
	var s unix.Stat_t
	if err := unix.Lstat(path, &s); err != nil {
		t.Fatal(err)
	}
	return profile.Root{
		Path:      path,
		ProfileID: profileID,
		Device:    uint64(s.Dev),
		Inode:     uint64(s.Ino),
		OwnerUID:  s.Uid,
		Mode:      uint32(s.Mode),
	}
}

// freshOnly leaves what an earlier fresh session leaves in an unused root, then
// drops the named entry.
func freshOnly(t *testing.T, root profile.Root, drop string) {
	t.Helper()
	s, err := freshrepo.Acquire(context.Background(), root, "earlier")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if drop == "" {
		return
	}
	matches, err := filepath.Glob(filepath.Join(root.Path, drop))
	if err != nil || len(matches) != 1 {
		t.Fatal("fresh entry missing", matches, err)
	}
	for _, p := range matches {
		if err = os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}
}

// A fresh session and this ordinary owner exclude each other before either
// creates anything.
func TestOrdinaryOwnerAndFreshSessionExcludeEachOther(t *testing.T) {
	setup := func(t *testing.T) (Root, string) {
		path, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		path = filepath.Join(path, "chat")
		if err = os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		s := freshRoot(t, path, "profile")
		return Root{
			Path:      path,
			ProfileID: s.ProfileID,
			Device:    s.Device,
			Inode:     s.Inode,
			OwnerUID:  s.OwnerUID,
		}, path
	}
	refused := func(t *testing.T, path string) {
		t.Helper()
		before := rootEntries(t, path)
		s := freshRoot(t, path, "profile")
		r, err := New(context.Background(), Root{
			Path:      path,
			ProfileID: s.ProfileID,
			Device:    s.Device,
			Inode:     s.Inode,
			OwnerUID:  s.OwnerUID,
		}, orderLimits)
		if r != nil {
			_ = r.Close()
		}
		var failed *Failure
		if !errors.As(err, &failed) || failed.Code != Refused || failed.OutcomeUnknown {
			t.Fatal("want a known refusal", err)
		}
		if after := rootEntries(t, path); !slices.Equal(before, after) {
			t.Fatal("refused owner changed the root", before, after)
		}
	}
	t.Run("fresh session first", func(t *testing.T) {
		root, path := setup(t)
		s, err := freshrepo.Acquire(context.Background(), freshRoot(t, path, root.ProfileID), "generation")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		refused(t, path)
		if err = s.Verify(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("ordinary owner first", func(t *testing.T) {
		root, path := setup(t)
		closeOwner := func() func() {
			r, err := New(context.Background(), root, orderLimits)
			if err != nil {
				t.Fatal(err)
			}
			return func() { _ = r.Close() }
		}()
		defer closeOwner()
		before := rootEntries(t, path)
		s, err := freshrepo.Acquire(context.Background(), freshRoot(t, path, root.ProfileID), "generation")
		if s != nil || err == nil {
			t.Fatal("fresh session admitted beside an ordinary owner", err)
		}
		if after := rootEntries(t, path); !slices.Equal(before, after) {
			t.Fatal("refused fresh session changed the root", before, after)
		}
	})
	t.Run("fresh session before its claim", func(t *testing.T) {
		_, path := setup(t)
		release, ok := rootLock(t, path, unix.LOCK_EX)
		if !ok {
			t.Fatal("unused root is locked")
		}
		defer release()
		refused(t, path)
	})
	for name, drop := range map[string]string{
		"claim and session": "",
		"claim alone":       "fresh-" + strings.Repeat("?", 64),
		"session alone":     "fresh-session.claim",
	} {
		t.Run("fresh only root, "+name, func(t *testing.T) {
			root, path := setup(t)
			freshOnly(t, freshRoot(t, path, root.ProfileID), drop)
			refused(t, path)
			s, err := freshrepo.Acquire(context.Background(), freshRoot(t, path, root.ProfileID), "generation")
			if err != nil {
				t.Fatal("fresh session refused after an ordinary open", err)
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Run("lock ends with the descriptor", func(t *testing.T) {
		for _, die := range []func(*Repo){
			func(r *Repo) {
				if err := r.Close(); err != nil {
					t.Fatal(err)
				}
			},
			// A dead process: its descriptors go and nothing else happens.
			func(r *Repo) {
				d := r.owner.disk.(*disk)
				for _, fd := range []int{d.claim, d.dir} {
					if err := unix.Close(fd); err != nil {
						t.Fatal(err)
					}
				}
			},
		} {
			root, path := setup(t)
			r, err := New(context.Background(), root, orderLimits)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := rootLock(t, path, unix.LOCK_EX); ok {
				t.Fatal("live owner does not hold the root")
			}
			die(r)
			release, ok := rootLock(t, path, unix.LOCK_EX)
			if !ok {
				t.Fatal("gone owner still holds the root")
			}
			release()
		}
	})
}

// slotBrowser gives every slot its own view, so two turns can be bound.
type slotBrowser struct {
	providerCodecBrowser
}

func (b *slotBrowser) Prepare(r browser.PrepareCommand) (*clientport.PrepareResult, error) {
	response, err := b.providerCodecBrowser.Prepare(r)
	if response != nil {
		response.Binding.Document.ViewID += "-" + r.Lease.Identity.OperationID
	}
	return response, err
}

// The production Repository on a real disposable root, ungated because it only
// writes its own temporary directory: every preparation is validated against the
// journal, which a queue that skipped an earlier waiting turn would not pass.
// The reopening reads the closed journal's bytes.
func TestNativeStagedPromotionJournalReopens(t *testing.T) {
	for name, c := range map[string]struct {
		confirm  bool
		keep     bool
		prepared []string
		kinds    []string
	}{
		"stage without confirm": {false, false, []string{"operation-b"}, []string{"admit", "admit", "enqueue"}},
		"confirm":               {true, true, []string{"operation", "operation-b"}, []string{"admit", "promote-conversation", "admit", "enqueue"}},
		"confirm refused":       {true, false, []string{"operation-b"}, []string{"admit", "promote-conversation", "cancel", "admit", "enqueue"}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			n := newPromotionJournal(t)
			if c.confirm {
				if err := n.staged.Confirm(ctx, func() bool { return c.keep }); err != nil {
					t.Fatal(err)
				}
			}
			n.admitOther(t)
			for _, operation := range c.prepared {
				prepared, err := prepareOn(n.service, ctx, 100)
				if err != nil || prepared.Reservation.Identity.OperationID != operation {
					t.Fatal("preparation", operation, prepared, err)
				}
			}
			if _, err := prepareOn(n.service, ctx, 100); !errors.Is(err, domain.ErrTurnNotFound) {
				t.Fatal("an unqueued turn was reserved", err)
			}
			kinds := []string{}
			for _, w := range n.reopen(t) {
				if w.Entry.Kind != "reserve" && w.Entry.Kind != "prepared" {
					kinds = append(kinds, string(w.Entry.Kind))
				}
			}
			if !reflect.DeepEqual(kinds, c.kinds) {
				t.Fatal("stored journal", kinds)
			}
		})
	}
}

// A crash between the two entries leaves a promotion without its cancel. The
// journal reopens, and replay holds the turn exactly as it holds any queued,
// undispatched one: waiting in FIFO order and cancellable as not dispatched.
func TestNativePromotionCrashBeforeItsCancelReplaysAsQueued(t *testing.T) {
	ctx := context.Background()
	n := newPromotionJournal(t)
	n.admitOther(t)
	// Closing the repository here is the process ending before the next write.
	if err := n.staged.Confirm(ctx, func() bool {
		if err := n.repository.Close(); err != nil {
			t.Error(err)
		}
		return false
	}); !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal(err)
	}
	writes := n.reopen(t)
	if last := writes[len(writes)-1].Entry; last.Kind != "promote-conversation" {
		t.Fatal("last stored entry", last.Kind)
	}
	queue, err := turn.NewQueue(scope.ProfileID, scope.BackendGeneration)
	if err != nil {
		t.Fatal(err)
	}
	queued := map[string]turn.Snapshot{}
	for _, w := range writes {
		e := w.Entry
		var after turn.Snapshot
		if e.Kind == "admit" {
			after, err = queue.Admit(identity(e.Binding), e.IntentDigest)
		} else {
			after, err = transition(queue, e, e.Before, repoport.JournalEntry{})
		}
		if err != nil {
			t.Fatal(e.Kind, err)
		}
		queued[e.Binding.OperationID] = after
	}
	promoted, ordinary := queued["operation"], queued["operation-b"]
	if promoted.Phase != turn.Pending || promoted.Phase != ordinary.Phase || promoted.Reserved || promoted.SendIntent || promoted.HasResult {
		t.Fatal(promoted, ordinary)
	}
	for _, operation := range []string{"operation-b", "operation"} {
		if reserved, err := queue.Reserve(); err != nil || reserved.Identity.OperationID != operation {
			t.Fatal("replayed FIFO", operation, reserved, err)
		}
	}
	// As today, no later owner restores this journal's queue.
	if r, err := New(ctx, n.root, n.limits); err == nil {
		defer func() { _ = r.Close() }()
		if _, err := lifecyclecap.New(ctx, scope, n.dependencies(r)); err == nil {
			t.Fatal("a later owner adopted the journal")
		}
	}
}

// promotionJournal is the production Repository on a real disposable root under
// the Chat owner, with one staged promotion.
type promotionJournal struct {
	root       Root
	limits     Limits
	repository *Repo
	service    *lifecyclecap.Capability
	staged     capabilityport.StagedTurn
	input      conversation.Input
}

func (n *promotionJournal) dependencies(r *Repo) lifecyclecap.Deps {
	return lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          r,
		Browser:          &slotBrowser{},
		Results:          &exactResults{},
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            Codec{},
	}
}

func newPromotionJournal(t *testing.T) *promotionJournal {
	t.Helper()
	ctx := context.Background()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		t.Fatal(err)
	}
	n := &promotionJournal{
		root: Root{
			Path:      path,
			ProfileID: scope.ProfileID,
			Device:    uint64(stat.Dev),
			Inode:     uint64(stat.Ino),
			OwnerUID:  stat.Uid,
		},
		limits: Limits{
			Bytes:   1 << 20,
			Records: 64,
		},
	}
	n.repository, err = New(ctx, n.root, n.limits)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.repository.Close() })
	deps := n.dependencies(n.repository)
	routes := &pages{Browser: deps.Browser}
	deps.Browser = routes
	n.service, err = lifecyclecap.New(ctx, scope, deps)
	if err != nil {
		t.Fatal(err)
	}
	pagesOf[n.service] = routes
	n.input = conversation.Input{
		Binding: binding(),
		Required: selection.RequiredControls{
			Model:  true,
			Effort: true,
		},
		Selection: selection.Selection{
			Provider:  "farol",
			Alias:     "chatgpt",
			AccountID: "fixture-account",
			ModelID:   "fixture-model",
			Effort:    "low",
		},
		Prompt: codecFixturePrompt,
	}
	h, err := admitOn(n.service, ctx, n.input.Binding, digest)
	if err != nil {
		t.Fatal(err)
	}
	stage, err := h.Stage(ctx, capabilityport.StageParams{
		Input:         n.input,
		Authorization: func(context.Context, capabilityport.SendCurrent) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	n.staged = stage
	return n
}

// admitOther queues an ordinary conversation beside the staged one.
func (n *promotionJournal) admitOther(t *testing.T) {
	t.Helper()
	other := n.input
	other.Binding.OperationID, other.Binding.TurnID, other.Binding.TaskID = "operation-b", "turn-b", "task-b"
	if _, err := createOn(n.service, context.Background(), other); err != nil {
		t.Fatal(err)
	}
}

// reopen closes the repository and reads the stored writes through the canonical
// decoder's checks.
func (n *promotionJournal) reopen(t *testing.T) []repoport.JournalWrite {
	t.Helper()
	if err := n.repository.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(n.root.Path, snapshotName))
	if err != nil {
		t.Fatal(err)
	}
	stored, err := decode(raw, n.limits)
	if err != nil {
		t.Fatal("stored journal", err)
	}
	turns := 0
	for _, w := range stored.Writes {
		if w.Entry.Kind == "admit" {
			turns++
		}
	}
	if turns != 2 {
		t.Fatal("reopen", turns)
	}
	return stored.Writes
}
