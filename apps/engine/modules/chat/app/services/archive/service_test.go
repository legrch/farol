package archive

import (
	"context"
	"errors"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// Pure consumer-port doubles only; no native storage/host/provider evidence.
type authorityFixture struct {
	scope  capabilityport.HistoryReadScope
	closed bool
	calls  int
}

func (a *authorityFixture) AdmitHistoryRead(context.Context) (capabilityport.HistoryReadLease, error) {
	return a, nil
}
func (a *authorityFixture) WithCurrent(ctx context.Context, inspect func(capabilityport.HistoryReadScope) error) error {
	a.calls++
	if a.closed || ctx.Err() != nil {
		return errors.New("withdrawn")
	}
	return inspect(a.scope)
}

type storeFixture struct {
	page         *repoport.ArchivePage
	reply        *repoport.ArchivedReply
	err          error
	listCalls    int
	readCalls    int
	selectedList repoport.ArchiveListSelection
	selectedRead repoport.ArchiveReadSelection
	afterIO      func()
}

func (s *storeFixture) ListStoredReplies(_ context.Context, query repoport.ArchiveListSelection) (*repoport.ArchivePage, error) {
	s.listCalls++
	s.selectedList = query
	if s.afterIO != nil {
		s.afterIO()
	}
	return s.page, s.err
}
func (s *storeFixture) ReadStoredReply(_ context.Context, query repoport.ArchiveReadSelection) (*repoport.ArchivedReply, error) {
	s.readCalls++
	s.selectedRead = query
	if s.afterIO != nil {
		s.afterIO()
	}
	return s.reply, s.err
}
func fixture(t *testing.T) (*Service, *authorityFixture, *storeFixture) {
	t.Helper()
	a := &authorityFixture{scope: capabilityport.HistoryReadScope{
		ProfileID:         "profile",
		BackendGeneration: "current",
		OwnerID:           "owner",
	}}
	summary := repoport.ArchiveSummary{
		Key:               strings.Repeat("a", 64),
		ProfileID:         "profile",
		OwnerID:           "owner",
		BackendGeneration: "old",
		OperationID:       "operation",
		ResultID:          "result",
		ConversationID:    "conversation",
		RecordedOutcome:   "completed",
		Bytes:             6,
		Digest:            [32]byte{1},
	}
	s := &storeFixture{
		page: &repoport.ArchivePage{
			Entries:    []repoport.ArchiveSummary{summary},
			Unresolved: true,
		},
		reply: &repoport.ArchivedReply{
			Summary: summary,
			Text:    "stored",
		},
	}
	service, err := New(journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "current",
	}, Deps{
		Authority: a,
		Store:     s,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, a, s
}
func TestNewDoesNotTouchAnOldArchive(t *testing.T) {
	_, a, s := fixture(t)
	if a.calls != 0 || s.listCalls != 0 || s.readCalls != 0 {
		t.Fatal("constructor inspected old storage")
	}
	for _, deps := range []Deps{{}, {Authority: a}, {Store: s}} {
		if v, err := New(journal.Scope{
			ProfileID:         "profile",
			BackendGeneration: "current",
		}, deps); v != nil || !errors.Is(err, Invalid) {
			t.Fatal("incomplete composition accepted", err)
		}
	}
}
