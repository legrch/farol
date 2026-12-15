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

func TestHistoryAuthorityConstructorRefusesInvalidInput(t *testing.T) {
	good := port.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	live, stop := context.WithCancel(context.Background())
	defer stop()
	ended, end := context.WithCancel(context.Background())
	end()
	ok := func() error { return nil }
	with := func(edit func(*port.HistoryReadScope)) port.HistoryReadScope {
		s := good
		edit(&s)
		return s
	}
	cases := []struct {
		name     string
		lifetime context.Context
		scope    port.HistoryReadScope
		qualify  func() error
	}{
		{"nil lifetime", nil, good, ok},
		{"ended lifetime", ended, good, ok},
		{"empty profile", live, with(func(s *port.HistoryReadScope) { s.ProfileID = "" }), ok},
		{"empty generation", live, with(func(s *port.HistoryReadScope) { s.BackendGeneration = "" }), ok},
		{"empty owner", live, with(func(s *port.HistoryReadScope) { s.OwnerID = "" }), ok},
		{"profile with space", live, with(func(s *port.HistoryReadScope) { s.ProfileID = "a b" }), ok},
		{"generation with newline", live, with(func(s *port.HistoryReadScope) { s.BackendGeneration = "a\nb" }), ok},
		{"owner with NUL", live, with(func(s *port.HistoryReadScope) { s.OwnerID = "a\x00b" }), ok},
		{"profile too long", live, with(func(s *port.HistoryReadScope) { s.ProfileID = strings.Repeat("a", 121) }), ok},
		{"nil qualify", live, good, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, err := newHistoryReadAuthority(c.lifetime, c.scope, c.qualify)
			if a != nil || err == nil || err.Error() != "chat_history_authority_invalid" {
				t.Fatal("invalid construction was admitted", a, err)
			}
		})
	}
	t.Run("qualify failure", func(t *testing.T) {
		boom := errors.New("root changed")
		a, err := newHistoryReadAuthority(live, good, func() error { return boom })
		if a != nil || !errors.Is(err, boom) {
			t.Fatal("failed qualification was admitted", a, err)
		}
	})
	t.Run("qualified at construction", func(t *testing.T) {
		calls := 0
		a, err := newHistoryReadAuthority(live, good, func() error { calls++; return nil })
		if err != nil || a == nil || calls != 1 {
			t.Fatal("construction did not qualify exactly once", a, err, calls)
		}
	})
}

func TestHistoryAuthorityAdmissionRefusals(t *testing.T) {
	scope := port.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	unavailable := func(t *testing.T, l port.HistoryReadLease, err error) {
		t.Helper()
		if l != nil || err == nil || err.Error() != "chat_history_authority_unavailable" {
			t.Fatal("unavailable authority admitted a read", l, err)
		}
	}
	t.Run("after close", func(t *testing.T) {
		a, err := newHistoryReadAuthority(context.Background(), scope, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		a.close()
		l, err := a.AdmitHistoryRead(context.Background())
		unavailable(t, l, err)
	})
	t.Run("after lifetime ends", func(t *testing.T) {
		life, stop := context.WithCancel(context.Background())
		a, err := newHistoryReadAuthority(life, scope, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		stop()
		l, err := a.AdmitHistoryRead(context.Background())
		unavailable(t, l, err)
	})
	t.Run("nil request context", func(t *testing.T) {
		a, err := newHistoryReadAuthority(context.Background(), scope, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		l, err := a.AdmitHistoryRead(nil)
		unavailable(t, l, err)
	})
	t.Run("ended request context", func(t *testing.T) {
		a, err := newHistoryReadAuthority(context.Background(), scope, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		l, err := a.AdmitHistoryRead(ctx)
		unavailable(t, l, err)
	})
	t.Run("nil authority", func(t *testing.T) {
		var a *historyReadAuthority
		l, err := a.AdmitHistoryRead(context.Background())
		unavailable(t, l, err)
		a.close()
	})
	t.Run("qualification fails at admission", func(t *testing.T) {
		boom := errors.New("root changed")
		failing := false
		a, err := newHistoryReadAuthority(context.Background(), scope, func() error {
			if failing {
				return boom
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		failing = true
		if l, err := a.AdmitHistoryRead(context.Background()); l != nil || !errors.Is(err, boom) {
			t.Fatal("failed qualification admitted a read", l, err)
		}
	})
}

func TestHistoryAuthorityWithCurrentRefusesUnusableLease(t *testing.T) {
	scope := port.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	a, err := newHistoryReadAuthority(context.Background(), scope, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	l, err := a.AdmitHistoryRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	invalid := func(err error) {
		t.Helper()
		if err == nil || err.Error() != "chat_history_authority_invalid" {
			t.Fatal("unusable lease was honoured", err)
		}
	}
	var nilLease *historyReadLease
	invalid(nilLease.WithCurrent(context.Background(), func(port.HistoryReadScope) error { t.Fatal("inspect ran"); return nil }))
	invalid((&historyReadLease{}).WithCurrent(context.Background(), func(port.HistoryReadScope) error { t.Fatal("inspect ran"); return nil }))
	invalid(l.WithCurrent(context.Background(), nil))
}

// Qualification brackets the inspection: it runs once before and once after
// the callback, and the callback's own error is returned unchanged without a
// second qualification.
func TestHistoryAuthorityQualifiesAroundInspection(t *testing.T) {
	scope := port.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	var order []string
	a, err := newHistoryReadAuthority(context.Background(), scope, func() error { order = append(order, "qualify"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	l, err := a.AdmitHistoryRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	order = nil
	if err := l.WithCurrent(context.Background(), func(port.HistoryReadScope) error { order = append(order, "inspect"); return nil }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []string{"qualify", "inspect", "qualify"}) {
		t.Fatal("qualification did not bracket inspection", order)
	}
	order = nil
	boom := errors.New("inspect failed")
	if err := l.WithCurrent(context.Background(), func(port.HistoryReadScope) error { order = append(order, "inspect"); return boom }); !errors.Is(err, boom) {
		t.Fatal("inspect error was replaced", err)
	}
	if !reflect.DeepEqual(order, []string{"qualify", "inspect"}) {
		t.Fatal("failed inspection qualified again", order)
	}
}

// A qualification failure before the inspection keeps the callback from
// running; one after it withholds the result with the qualification error.
func TestHistoryAuthorityQualificationFailureBeforeAndAfterInspection(t *testing.T) {
	scope := port.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	boom := errors.New("root changed")
	for _, failAt := range []int{1, 2} {
		calls, armed := 0, false
		a, err := newHistoryReadAuthority(context.Background(), scope, func() error {
			if !armed {
				return nil
			}
			calls++
			if calls == failAt {
				return boom
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		l, err := a.AdmitHistoryRead(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		armed = true
		inspected := 0
		err = l.WithCurrent(context.Background(), func(port.HistoryReadScope) error { inspected++; return nil })
		if !errors.Is(err, boom) || (failAt == 1 && inspected != 0) || (failAt == 2 && inspected != 1) {
			t.Fatal("qualification failure was not honoured", failAt, inspected, err)
		}
	}
}

// A request that ends during the inspection is refused with the unavailable
// code, never with the callback's success.
func TestHistoryAuthorityRequestEndingDuringInspectionIsUnavailable(t *testing.T) {
	scope := port.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	a, err := newHistoryReadAuthority(context.Background(), scope, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l, err := a.AdmitHistoryRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = l.WithCurrent(ctx, func(port.HistoryReadScope) error { cancel(); return nil })
	if err == nil || err.Error() != "chat_history_authority_unavailable" {
		t.Fatal("request ending during inspection was admitted", err)
	}
}
