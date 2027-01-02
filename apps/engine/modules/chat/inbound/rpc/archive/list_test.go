package archive

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	historycap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/history"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	archivesvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/pkg/envelope"
)

// testGate is the dedicated per-owner serialization the composition injects.
type testGate struct {
	sync.Mutex
}

// countingArchive is a stored-reply archive that only counts its calls; the
// real authority in front of it is what this test exercises.
type countingArchive struct {
	calls int
}

func (s *countingArchive) ListStoredReplies(context.Context, repoport.ArchiveListSelection) (*repoport.ArchivePage, error) {
	s.calls++
	return &repoport.ArchivePage{Entries: []repoport.ArchiveSummary{}}, nil
}

func (s *countingArchive) ReadStoredReply(context.Context, repoport.ArchiveReadSelection) (*repoport.ArchivedReply, error) {
	s.calls++
	return nil, errors.New("absent")
}

// A closed history authority refuses a retired read through the Chat desktop
// adapter before the archive is touched, and keeps refusing afterwards.
func TestRetiredArchiveRefusesAfterHistoryAuthorityCloses(t *testing.T) {
	a, err := historycap.New(context.Background(), capabilityport.HistoryReadScope{
		ProfileID:         "profile",
		BackendGeneration: "current",
		OwnerID:           "owner",
	}, new(testGate), profileRoot(func() error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	store := &countingArchive{}
	service, err := archivesvc.New(journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "current",
	}, archivesvc.Deps{
		Authority: a,
		Store:     store,
	})
	if err != nil {
		t.Fatal(err)
	}
	methods := served(t, service)
	list := func() *envelope.Outcome {
		out, err := methods["chat.retired.list"].Handle(context.Background(), envelope.Request{Body: json.RawMessage(`{"after":""}`)})
		if err != nil || out == nil {
			t.Fatal(out, err)
		}
		return out
	}
	if out := list(); out.Status != "ok" || store.calls != 1 {
		t.Fatal("open authority refused the retired archive", out)
	}
	a.Close()
	refused := envelope.Outcome{
		Status: "refused",
		Code:   "CHAT_ARCHIVE_REFUSED",
	}
	for range 2 {
		if out := list(); !reflect.DeepEqual(*out, refused) || store.calls != 1 {
			t.Fatal("closed authority reached the archive", out, store.calls)
		}
	}
	read, _ := json.Marshal(map[string]string{
		"key":    strings.Repeat("a", 64),
		"digest": strings.Repeat("a", 64),
	})
	if out, err := methods["chat.retired.read"].Handle(context.Background(), envelope.Request{Body: read}); err != nil || !reflect.DeepEqual(*out, refused) || store.calls != 1 {
		t.Fatal("closed authority read the archive", out, err)
	}
}

// profileRoot is a profile root that answers as a test says.
type profileRoot func() error

func (r profileRoot) Qualify() error {
	return r()
}
