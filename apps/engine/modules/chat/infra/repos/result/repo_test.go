package result

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/pkg/profile"
)

// CPU storage only. It models publication/failed readback, not native filesystem
// durability, physical identity, process ownership or current read authority.
type resultStorageFixture struct {
	child        journal.Root
	files        map[string][]byte
	appendErr    error
	readErr      error
	inventoryErr error
	poisonErr    error
	closeErr     error
	poisonCalls  int
	appendCalls  int
	closeCalls   int
	afterAppend  func()
	afterRead    func(string)
	poisoned     bool
	corruptRead  bool
}

func (s *resultStorageFixture) identity() journal.Root { return s.child }
func (s *resultStorageFixture) inventory(context.Context) ([]string, error) {
	if s.poisoned {
		return nil, Unknown
	}
	if s.inventoryErr != nil {
		return nil, s.inventoryErr
	}
	keys := make([]string, 0, len(s.files))
	for key := range s.files {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys, nil
}
func (s *resultStorageFixture) read(_ context.Context, key string) ([]byte, error) {
	if s.readErr != nil {
		return nil, s.readErr
	}
	raw, ok := s.files[key]
	if !ok {
		return nil, Unknown
	}
	raw = append([]byte(nil), raw...)
	if s.corruptRead {
		raw[len(raw)-1] ^= 1
	}
	if s.afterRead != nil {
		s.afterRead(key)
	}
	return raw, nil
}
func (s *resultStorageFixture) append(_ context.Context, key string, raw []byte) error {
	s.appendCalls++
	if _, ok := s.files[key]; ok {
		return Conflict
	}
	s.files[key] = append([]byte(nil), raw...)
	if s.afterAppend != nil {
		s.afterAppend()
	}
	return s.appendErr
}
func (s *resultStorageFixture) poison() error {
	s.poisonCalls++
	if s.poisonErr == nil {
		s.poisoned = true
	}
	return s.poisonErr
}
func (s *resultStorageFixture) close() error { s.closeCalls++; return s.closeErr }
func durableFixture(t *testing.T, limits Limits) (*Repo, *resultStorageFixture, context.CancelFunc) {
	t.Helper()
	life, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	root := Root{
		Path:      "/fixture/chat",
		ProfileID: "profile",
		Identity: journal.Root{
			Device:   1,
			Inode:    2,
			OwnerUID: 3,
		},
	}
	s := &resultStorageFixture{
		child: journal.Root{
			Device:   1,
			Inode:    4,
			OwnerUID: 3,
		},
		files: make(map[string][]byte),
	}
	n, err := newResultOwner(context.Background(), life, root, scopeFixture(), limits, s)
	if err != nil {
		t.Fatal(err)
	}
	return n, s, cancel
}
func reopenFixture(t *testing.T, n *Repo, s *resultStorageFixture, scope journal.Scope) *Repo {
	t.Helper()
	next, err := newResultOwner(context.Background(), context.Background(), n.root, scope, n.limits, s)
	if err != nil {
		t.Fatal(err)
	}
	return next
}
func resultReadFixture(r *repoport.RetainReceipt) repoport.ReadResultParams {
	return repoport.ReadResultParams{
		Binding:     r.Binding,
		Result:      r.Result,
		Publication: r.Publication,
	}
}
func conversationResultFixture() repoport.RetainResultParams {
	q := requestFixture()
	s := selection.Selection{
		Provider:  "farol",
		Alias:     "chatgpt",
		AccountID: "account",
		ModelID:   "model",
		Effort:    "low",
	}
	f := (selection.Facts{
		Model: selection.ControlFact{
			Value:   "model",
			Literal: "Model",
			Source:  selection.FactPublicControl,
		},
		ObservedAtMillis: 1,
	}).Projection()
	q.Conversation = conversation.Retained{
		ProviderConversationID: "conversation",
		ProviderUserTurnID:     "user",
		ProviderReplyID:        "reply",
		Requested:              s,
		Observed:               f,
		Complete:               true,
		Evidence: selection.Evidence{
			Requested:         s,
			Admitted:          s,
			Observed:          f,
			ResolutionSource:  "unknown",
			AdmissionSource:   "chat-policy",
			ObservationSource: "field-facts",
			PinnedSource:      "configured-pinned-scope",
			EvidenceID:        "evidence",
		},
	}
	return q
}

func TestDurableResultFailedUnknownMarkerBoundaryRemainsUnqualified(t *testing.T) {
	n, s, _ := durableFixture(t, TextLimits())
	r, err := n.RetainResult(context.Background(), requestFixture())
	if err != nil {
		t.Fatal(err)
	}
	s.poisonErr = Unknown
	if err := n.FenceResults(context.Background()); !errors.Is(err, Unknown) {
		t.Fatal("failed marker claimed success", err)
	}
	if err := n.FenceResults(context.Background()); !errors.Is(err, Unknown) || s.poisonCalls != 1 {
		t.Fatal("failed fence retried", err)
	}
	if _, err := n.ReadResult(context.Background(), resultReadFixture(r)); !errors.Is(err, Unknown) {
		t.Fatal("live owner unfenced", err)
	}
	// Deliberate limit: valid committed bytes plus a marker that never persisted
	// cannot reveal a lost caller outcome to a new process. Boot/journal service
	// must deny reopening/exposure without independent original terminal evidence.
	next := reopenFixture(t, n, s, n.scope)
	if _, err := next.ReadResult(context.Background(), resultReadFixture(r)); err != nil {
		t.Fatal("fixture no longer models impossible reload boundary", err)
	}
	if _, err := next.RetainResult(context.Background(), requestFixture()); !errors.Is(err, Unknown) {
		t.Fatal("reload upgraded retry", err)
	}
}

func TestDurableResultCancellationCloseAndConcurrentBounds(t *testing.T) {
	n, s, cancel := durableFixture(t, Limits{
		Results:     8,
		ResultBytes: 1,
		TotalBytes:  8,
	})
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			q := requestFixture()
			q.Binding.OperationID = fmt.Sprintf("operation-%d", i)
			q.Payload = []byte{byte(i)}
			_, err := n.RetainResult(context.Background(), q)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		} else if !errors.Is(err, Capacity) {
			t.Fatal(err)
		}
	}
	if success != 8 || len(s.files) != 8 || s.appendCalls != 8 {
		t.Fatal("concurrency escaped bounds")
	}
	cancel()
	if _, err := n.RetainResult(context.Background(), requestFixture()); !errors.Is(err, Unavailable) {
		t.Fatal("ended lifetime used", err)
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	if err := n.Close(); err != nil || s.closeCalls != 1 || len(s.files) != 8 {
		t.Fatal("close destroyed files or retried", err)
	}
}

func TestDurableResultCloseFailureClassifiedAndNeverRetried(t *testing.T) {
	n, s, _ := durableFixture(t, TextLimits())
	s.closeErr = errors.New("private path must not escape")
	err := n.Close()
	if !errors.Is(err, Unknown) || err.Error() != string(Unknown) {
		t.Fatal("raw close error escaped", err)
	}
	if err := n.Close(); !errors.Is(err, Unknown) || s.closeCalls != 1 {
		t.Fatal("close failure retried", err)
	}
}

func scopeFixture() journal.Scope {
	return journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}
}

func bindingFixture() turn.TurnBinding {
	return turn.TurnBinding{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task",
		TaskEpoch:         11,
		ParticipantID:     "participant",
		TurnID:            "turn",
		OperationID:       "operation",
		TurnGeneration:    9007199254740993,
	}
}

func requestFixture() repoport.RetainResultParams {
	return repoport.RetainResultParams{
		Binding: bindingFixture(),
		Result: turn.Result{
			ID:      "result",
			Outcome: turn.Completed,
			Code:    "COMPLETED",
		},
		Payload: []byte("real retained bytes"),
	}
}

type nilContextFixture struct {
	context.Context
}

func TestRootOfNamesEveryFieldOfTheChatAndRetiredRoots(t *testing.T) {
	chat := RootOf(profile.Root{
		Path:      "/chat",
		ProfileID: "profile",
		Device:    11,
		Inode:     23,
		OwnerUID:  501,
	})
	if chat != (Root{
		Path:      "/chat",
		ProfileID: "profile",
		Identity: journal.Root{
			Device:   11,
			Inode:    23,
			OwnerUID: 501,
		},
	}) {
		t.Fatalf("chat root = %+v", chat)
	}
	retired := RetiredRootOf(profile.Binding{
		ProfileID: "bound",
		Root:      "/profile",
		Device:    31,
		Inode:     37,
	}, "scope", 503)
	if retired != (Root{
		Path:      "/profile",
		ProfileID: "scope",
		Identity: journal.Root{
			Device:   31,
			Inode:    37,
			OwnerUID: 503,
		},
	}) {
		t.Fatalf("retired root = %+v", retired)
	}
}
