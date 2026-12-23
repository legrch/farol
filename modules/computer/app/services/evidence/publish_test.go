package evidence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/audit"
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/modules/computer/domain/evidence"
)

type owners struct {
	read     repo.AuditRead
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

func (o *owners) Retained(_ context.Context, writer string, labels []audit.Label) (repo.AuditRead, error) {
	o.writer, o.labels = writer, labels
	return o.read, o.readErr
}

func (o *owners) Shown(context.Context) (*document.Object, string, error) {
	return o.document, o.code, o.shownErr
}

func (o *owners) Replace(_ context.Context, target string, content []byte) (string, error) {
	o.writes++
	o.target, o.written = target, content
	return "support.json", o.writeErr
}

func publish(t *testing.T, o *owners, cmd PublishCommand) (map[string]any, *PublishResult, error) {
	t.Helper()
	result, err := New(Dependencies{Log: o, Settings: o, Files: o}).Publish(context.Background(), cmd)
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
	return d.With("computer.workspaces", []any{document.New(document.Pair{Key: "workspaceId", Value: "w"},
		document.Pair{Key: "label", Value: "Docs"})})
}

// The log is read under the saved workspace names, without the desktop's own
// stored counts: the newer ones it sends are added.
func TestPublishReadsTheOwnersAndWritesOnce(t *testing.T) {
	o := &owners{document: saved(t), read: repo.AuditRead{Counters: audit.Counters{DroppedEntries: 1}, Corrupt: 2}}
	report, result, err := publish(t, o, PublishCommand{Target: "/chosen/support.json", Writer: "writer",
		Counters: audit.Counters{DroppedEntries: 3}, Active: []string{"running"},
		Facts: evidence.Facts{GeneratedAt: "2026-12-23T11:00:00.000Z"}})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(o.written)
	if o.writes != 1 || o.target != "/chosen/support.json" || o.writer != "writer" ||
		!slices.Equal(o.labels, []audit.Label{{WorkspaceID: "w", Label: "Docs"}}) ||
		*result != (PublishResult{FileName: "support.json", Bytes: uint32(len(o.written)), SHA256: hex.EncodeToString(sum[:])}) {
		t.Fatal(o.writes, o.target, o.writer, o.labels, result)
	}
	operations := report["operations"].(map[string]any)
	if operations["droppedEntries"] != 4.0 || operations["corruptLines"] != 2.0 || len(operations["activeLifecycleIds"].([]any)) != 0 {
		t.Fatal(operations)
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
	if result, err := New(Dependencies{Log: o, Settings: o, Files: o}).Publish(ended, PublishCommand{}); result != nil || err == nil || o.writes != 0 {
		t.Fatal(result, err, o.writes)
	}
}
