package boot

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
	chatarchive "github.com/legrch/farol/modules/chat/app/services/archive"
	archivedesktop "github.com/legrch/farol/modules/chat/desktop/archive"
	"github.com/legrch/farol/transport/desktop"
)

func TestHistoryAuthorityPinsCurrentOwnerWithoutExecutionAuthority(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scope := port.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	qualified := true
	a, err := newHistoryReadAuthority(ctx, scope, func() error {
		if !qualified {
			return errors.New("root changed")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	l, err := a.AdmitHistoryRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	inspect := func(actual port.HistoryReadScope) error {
		calls++
		if actual != scope {
			t.Fatal("reader identity crossed")
		}
		return nil
	}
	if err := l.WithCurrent(ctx, inspect); err != nil || calls != 1 {
		t.Fatal(err)
	}
	qualified = false
	if err := l.WithCurrent(ctx, inspect); err == nil || calls != 1 {
		t.Fatal("root change authorized read")
	}
	qualified = true
	a.close()
	a.close()
	if err := l.WithCurrent(ctx, inspect); err == nil || calls != 1 {
		t.Fatal("closed lifetime revived lease")
	}
	if l, err := a.AdmitHistoryRead(ctx); err == nil || l != nil {
		t.Fatal("closed lifetime admitted new read")
	}
	// A new owner object never changes the original lease's captured lifetime.
	next, err := newHistoryReadAuthority(ctx, port.HistoryReadScope{ProfileID: "profile", BackendGeneration: "next", OwnerID: "other"}, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer next.close()
	if err := l.WithCurrent(ctx, inspect); err == nil {
		t.Fatal("replacement owner revived old lease")
	}
}

func TestHistoryAuthorityChecksCancellationBeforeAndAfterInspection(t *testing.T) {
	for _, fault := range []string{"before-request", "during-request", "lifetime", "physical-after"} {
		t.Run(fault, func(t *testing.T) {
			life, stop := context.WithCancel(context.Background())
			defer stop()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			physical := true
			a, err := newHistoryReadAuthority(life, port.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}, func() error {
				if !physical {
					return errors.New("root crossed")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			l, err := a.AdmitHistoryRead(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if fault == "before-request" {
				cancel()
			}
			if fault == "lifetime" {
				stop()
			}
			err = l.WithCurrent(ctx, func(port.HistoryReadScope) error {
				if fault == "during-request" {
					cancel()
				}
				if fault == "physical-after" {
					physical = false
				}
				return nil
			})
			if err == nil {
				t.Fatal("late invalidation exposed read scope")
			}
		})
	}
}

// countingArchive is a stored-reply archive that only counts its calls; the
// real authority in front of it is what this test exercises.
type countingArchive struct{ calls int }

func (s *countingArchive) ListStoredReplies(context.Context, port.ArchiveListSelection) (*port.ArchivePage, error) {
	s.calls++
	return &port.ArchivePage{Entries: []port.ArchiveSummary{}}, nil
}
func (s *countingArchive) ReadStoredReply(context.Context, port.ArchiveReadSelection) (*port.ArchivedReply, error) {
	s.calls++
	return nil, errors.New("absent")
}

// A closed history authority refuses a retired read through the Chat desktop
// adapter before the archive is touched, and keeps refusing afterwards.
func TestHistoryAuthorityClosedRefusesRetiredArchiveBeforeStore(t *testing.T) {
	a, err := newHistoryReadAuthority(context.Background(), port.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	store := &countingArchive{}
	service, err := chatarchive.New(port.JournalScope{ProfileID: "profile", BackendGeneration: "current"}, chatarchive.Dependencies{Authority: a, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	methods := archivedesktop.Methods(service)
	list := func() *desktop.Outcome {
		out, err := methods["chat.retired.list"].Handle(context.Background(), desktop.Request{Body: json.RawMessage(`{"after":""}`)})
		if err != nil || out == nil {
			t.Fatal(out, err)
		}
		return out
	}
	if out := list(); out.Status != "ok" || store.calls != 1 {
		t.Fatal("open authority refused the retired archive", out)
	}
	a.close()
	refused := desktop.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_REFUSED"}
	for range 2 {
		if out := list(); !reflect.DeepEqual(*out, refused) || store.calls != 1 {
			t.Fatal("closed authority reached the archive", out, store.calls)
		}
	}
	read, _ := json.Marshal(map[string]string{"key": strings.Repeat("a", 64), "digest": strings.Repeat("a", 64)})
	if out, err := methods["chat.retired.read"].Handle(context.Background(), desktop.Request{Body: read}); err != nil || !reflect.DeepEqual(*out, refused) || store.calls != 1 {
		t.Fatal("closed authority read the archive", out, err)
	}
}
