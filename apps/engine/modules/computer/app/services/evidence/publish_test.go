package evidence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/evidence"
	"github.com/legrch/farol/pkg/fake"
)

type owners struct {
	read     audit.Read
	readErr  error
	document *document.Object
	code     string
	shownErr error
	writeErr error

	writer  string
	labels  []audit.Label
	target  string
	written []byte
	writes  int
}

func (o *owners) Retained(_ context.Context, params capabilityport.RetainedParams) (audit.Read, error) {
	o.writer, o.labels = params.Writer, params.Labels
	return o.read, o.readErr
}

func (o *owners) Shown(context.Context) (*peerport.ShownResult, error) {
	if o.shownErr != nil {
		return nil, o.shownErr
	}
	return &peerport.ShownResult{
		Document: o.document,
		Code:     o.code,
	}, nil
}

func (o *owners) Replace(_ context.Context, p repoport.ReplaceParams) (string, error) {
	publish := p.Publish

	publish()
	o.writes++
	o.target, o.written = p.Target, p.Content
	return "support.json", o.writeErr
}

func publish(t *testing.T, o *owners, cmd PublishCommand) (map[string]any, *PublishResult, error) {
	t.Helper()
	result, err := New(Deps{
		Log:      o,
		Settings: o,
		Files:    o,
		Timers:   &fake.Timers{},
	}).Publish(context.Background(), cmd)
	var report map[string]any
	if o.written != nil && json.Unmarshal(o.written, &report) != nil {
		t.Fatal(string(o.written))
	}
	return report, result, err
}

func saved(t *testing.T) *document.Object {
	t.Helper()
	d, err := document.Default("00000001-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	return d.With("computer.workspaces", []any{document.New(document.Pair{
		Key:   "workspaceId",
		Value: "w",
	},
		document.Pair{
			Key:   "label",
			Value: "Docs",
		})})
}

// The log is read under the saved workspace names, without the desktop's own
// stored counts: the newer ones it sends are added.
func TestPublishReadsTheOwnersAndWritesOnce(t *testing.T) {
	o := &owners{
		document: saved(t),
		read: audit.Read{
			Counters: audit.Counters{DroppedEntries: 1},
			Corrupt:  2,
		},
	}
	report, result, err := publish(t, o, PublishCommand{
		Target:   "/chosen/support.json",
		Writer:   "writer",
		Counters: audit.Counters{DroppedEntries: 3},
		Active:   []string{"running"},
		Facts:    evidence.Facts{GeneratedAt: "2026-12-23T11:00:00.000Z"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(o.written)
	if o.writes != 1 || o.target != "/chosen/support.json" || o.writer != "writer" ||
		!slices.Equal(o.labels, []audit.Label{{WorkspaceID: "w", Label: "Docs"}}) ||
		*result != (PublishResult{
			FileName: "support.json",
			Bytes:    uint32(len(o.written)),
			SHA256:   hex.EncodeToString(sum[:]),
		}) {
		t.Fatal(o.writes, o.target, o.writer, o.labels, result)
	}
	operations := report["operations"].(map[string]any)
	if operations["droppedEntries"] != 4.0 || operations["corruptLines"] != 2.0 || len(operations["activeLifecycleIds"].([]any)) != 0 {
		t.Fatal(operations)
	}
}

// A diagnostics file can hold anything, and so can what the desktop counted:
// the file says only that something unrecognized was rejected.
func TestPublishSendsNothingPlantedInTheCounts(t *testing.T) {
	planted := func(value string) audit.Counters {
		return audit.Counters{
			RejectedMetadata: 1,
			RecentRejections: []audit.Rejection{
				{Kind: value, Issues: []audit.Issue{{Path: value, Code: value}}}},
		}
	}
	o := &owners{
		document: saved(t),
		read:     audit.Read{Counters: planted("sk-live-abc123")},
	}
	if _, _, err := publish(t, o, PublishCommand{
		Target:   "/chosen/support.json",
		Counters: planted("192.168.1.20"),
	}); err != nil {
		t.Fatal(err)
	}
	got := string(o.written)
	if strings.Contains(got, "sk-live-abc123") || strings.Contains(got, "192.168.1.20") ||
		strings.Count(got, `"kind": "unrecognized"`) != 2 {
		t.Fatal(got)
	}
}

func TestPublishSaysWhatItCouldNotRead(t *testing.T) {
	for name, o := range map[string]*owners{
		"no document": {code: "SETTINGS_CORRUPT", readErr: errors.New("/private/log")},
		"no owner":    {shownErr: errors.New("/private/settings"), readErr: errors.New("/private/log")},
	} {
		report, _, err := publish(t, o, PublishCommand{Active: []string{"running"}})
		if err != nil {
			t.Fatal(name, err)
		}
		want := "SETTINGS_CORRUPT"
		if o.shownErr != nil {
			want = "SETTINGS_READ_FAILED"
		}
		operations := report["operations"].(map[string]any)
		if report["configuration"].(map[string]any)["error"] != want || operations["readIncomplete"] != true ||
			len(operations["activeLifecycleIds"].([]any)) != 0 || strings.Contains(string(o.written), "private") {
			t.Fatal(name, string(o.written))
		}
	}
}

func TestPublishKeepsTheClassOfAFailure(t *testing.T) {
	broken := errors.New("broken")
	o := &owners{writeErr: broken}
	if _, result, err := publish(t, o, PublishCommand{}); result != nil || err != broken || o.writes != 1 {
		t.Fatal(result, err, o.writes)
	}
	o = &owners{}
	if _, result, err := publish(t, o, PublishCommand{Facts: evidence.Facts{GeneratedAt: strings.Repeat("x", 70<<10)}}); result != nil || err == nil || o.writes != 0 {
		t.Fatal(result, err, o.writes)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	o = &owners{}
	if result, err := New(Deps{
		Log:      o,
		Settings: o,
		Files:    o,
		Timers:   &fake.Timers{},
	}).Publish(ended, PublishCommand{}); result != nil || err == nil || o.writes != 0 {
		t.Fatal(result, err, o.writes)
	}
}

// folderThatHangs stops a write before or after it asks to put the file in
// place, until the test releases it.
type folderThatHangs struct {
	after    bool
	entered  chan struct{}
	release  chan struct{}
	returned chan bool
}

func hangs(after bool) *folderThatHangs {
	return &folderThatHangs{
		after:    after,
		entered:  make(chan struct{}, 8),
		release:  make(chan struct{}),
		returned: make(chan bool, 8),
	}
}

func (f *folderThatHangs) Replace(_ context.Context, p repoport.ReplaceParams) (string, error) {
	publish := p.Publish

	var may bool
	if f.after {
		may = publish()
	}
	f.entered <- struct{}{}
	<-f.release
	if !f.after {
		may = publish()
	}
	f.returned <- may
	return "support.json", nil
}

type published struct {
	result *PublishResult
	err    error
}

func start(service *Service, ctx context.Context) <-chan published {
	out := make(chan published, 1)
	go func() {
		result, err := service.Publish(ctx, PublishCommand{})
		out <- published{result, err}
	}()
	return out
}

func kindOf(t *testing.T, got published, kind failure.Kind, code string) {
	t.Helper()
	var coded *failure.Error
	if got.result != nil || !errors.As(got.err, &coded) || coded.Kind() != kind || coded.Code() != code {
		t.Fatal(got.result, got.err)
	}
}

func TestPublishAnswersForAFolderThatDoesNot(t *testing.T) {
	for name, c := range map[string]struct {
		after  bool
		leaves bool
		kind   failure.Kind
		code   string
	}{
		"limit before the decision": {false, false, failure.Refused, codeFailed},
		"limit after the decision":  {true, false, failure.Unknown, codeUnknown},
		"caller left before it":     {false, true, failure.Refused, codeFailed},
		"caller left after it":      {true, true, failure.Unknown, codeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			o, files, timers := &owners{}, hangs(c.after), &fake.Timers{}
			service := New(Deps{
				Log:      o,
				Settings: o,
				Files:    files,
				Timers:   timers,
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			answer := start(service, ctx)
			<-files.entered
			if c.leaves {
				cancel()
			} else if !timers.Fire(0, time.Time{}) {
				t.Fatal("no limit")
			}
			kindOf(t, <-answer, c.kind, c.code)
			if !slices.Equal(timers.Durations(), []time.Duration{20 * time.Second}) || !timers.Stopped(0) {
				t.Fatal(timers.Durations())
			}
			close(files.release)
			// Given up before the decision, the write is told no when it asks.
			if may := <-files.returned; may != c.after {
				t.Fatal("may still publish", may)
			}
		})
	}
}

// Four folders that do not answer are the most that are held; the next is
// refused before anything is read, and a place is free again when one returns.
func TestPublishHoldsAtMostFourStalledWrites(t *testing.T) {
	o, files, timers := &owners{}, hangs(true), &fake.Timers{}
	service := New(Deps{
		Log:      o,
		Settings: o,
		Files:    files,
		Timers:   timers,
	})
	for i := range 4 {
		answer := start(service, context.Background())
		<-files.entered
		timers.Fire(i, time.Time{})
		kindOf(t, <-answer, failure.Unknown, codeUnknown)
	}
	kindOf(t, <-start(service, context.Background()), failure.Refused, codeFailed)
	if len(files.entered) != 0 || len(timers.Durations()) != 4 {
		t.Fatal("a fifth began", timers.Durations())
	}
	files.release <- struct{}{}
	<-files.returned
	for len(service.writing) == 4 {
		runtime.Gosched()
	}
	answer := start(service, context.Background())
	<-files.entered
	close(files.release)
	if got := <-answer; got.err != nil || got.result.FileName != "support.json" {
		t.Fatal(got.err)
	}
}

// Without a core the report says that neither the log nor the settings were
// read, and carries what the desktop counted.
func TestPublishOverOwnersThatAreNotThere(t *testing.T) {
	o := &owners{}
	if _, err := New(Deps{
		Log:      Unread{},
		Settings: Unread{},
		Files:    o,
		Timers:   &fake.Timers{},
	}).Publish(context.Background(),
		PublishCommand{
			Counters: audit.Counters{DroppedEntries: 3},
			Active:   []string{"running"},
		}); err != nil {
		t.Fatal(err)
	}
	var report map[string]any
	if err := json.Unmarshal(o.written, &report); err != nil {
		t.Fatal(err)
	}
	operations := report["operations"].(map[string]any)
	if report["configuration"].(map[string]any)["error"] != evidence.CodeSettingsUnread || operations["readIncomplete"] != true ||
		operations["droppedEntries"] != 3.0 || len(operations["entries"].([]any)) != 0 || len(operations["activeLifecycleIds"].([]any)) != 0 {
		t.Fatal(string(o.written))
	}
}
