//go:build darwin || linux

package retirement_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	deliverycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/role"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

func prepareRequest(t *testing.T) envelope.Request {
	t.Helper()
	raw, err := json.Marshal(wire.CoreRetirementPrepare{HandoffId: "handoff-1"})
	if err != nil {
		t.Fatal(err)
	}
	return envelope.Request{
		OperationID: "prepare-handoff-1",
		Body:        raw,
	}
}

func pollBrowser(t *testing.T, runtime *role.Runtime) *envelope.Outcome {
	t.Helper()
	return runtime.Call(t, "chat.browser.next", "", wire.BrowserNext{DeadlineMillis: envelope.Decimal(uint64(time.Now().Add(20 * time.Millisecond).UnixMilli()))})
}

// Over the real engine a retirement passes its owners: the answer is clean, the
// Chat journal is retired, one handoff is published and what takes new work is
// refused after it. The order and the first failed step are tested beside the
// drain capability.
func TestNativeRetirementEndsNewWorkOfEveryOwner(t *testing.T) {
	role.Native(t)
	launch, runtime := serving(t)
	journal := journalBytes(t, launch)
	if polled := pollBrowser(t, runtime); polled.Status != "ok" {
		t.Fatal("open browser polling", polled)
	}
	out := runtime.Prepare(t, "handoff-1")
	if out.Status != "ok" || out.Code != "" {
		t.Fatal("answer", out)
	}
	if bytes.Equal(journal, journalBytes(t, launch)) {
		t.Error("the Chat journal was not retired")
	}
	requireHandoffNames(t, launch, 1, "")
	if again := runtime.Call(t, "computer.settings.document.publish", "publish-after", wire.Empty{}); again.Status == "ok" &&
		role.Data[wire.SettingsDocumentAnswer](t, again).State.Publication != nil {
		t.Error("a publication was made after the retirement")
	}
	if read := runtime.Call(t, "chat.history.list", "", wire.ChatHistoryListRequest{}); read.Status == "ok" {
		t.Error("the history reader stayed open")
	}
	// A quiesced poll answers at once; an open one waits for its deadline.
	polled := make(chan struct{})
	go func() {
		defer close(polled)
		out, err := runtime.Ask(context.Background(), "chat.browser.next", "",
			wire.BrowserNext{DeadlineMillis: envelope.Decimal(uint64(time.Now().Add(4 * time.Second).UnixMilli()))})
		if err != nil || out == nil || out.Status != "ok" {
			t.Error("quiesced poll", out, err)
		}
	}()
	_ = within(t, polled, 2*time.Second, "browser polling was not quiesced")
	next := runtime.Call(t, "computer.settings.document.next", "",
		wire.SettingsDocumentNext{
			After:          "18446744073709551615",
			DeadlineMillis: envelope.Decimal(uint64(time.Now().Add(100 * time.Millisecond).UnixMilli())),
		})
	if next.Status != "unavailable" || next.Code != "settings_document_quiet" {
		t.Error("the settings document still waits", next)
	}
}

// pendEdit saves an edit of the settings as sent and not answered, as a run that
// ended inside it leaves the settings file.
func pendEdit(t *testing.T, launch role.Launch) {
	t.Helper()
	file, err := settingsrepo.Open(launch.StateDirectory)
	if err != nil {
		t.Fatal(err)
	}
	saved := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:   "build",
		Documents: file,
		IDs:       fixtureIDs(func() string { return "00000000-0000-4000-8000-0000000000aa" }),
	}))
	_ = saved.Initialize(context.Background(), false)
	held := deliverycap.Record(saved, settings.Scope{
		ProfileID: launch.Profile.ProfileID,
		OwnerID:   launch.OwnerID,
	})
	before, err := held.LoadDelivery(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out, err := held.SaveDelivery(context.Background(), delivery.Change{
		Expected: before,
		Next: &delivery.Pending{
			Backend:            "go-owner-v2",
			OperationID:        "00000000-0000-4000-8000-0000000000bb",
			ProfileID:          launch.Profile.ProfileID,
			ComputerGeneration: before.Current.Generation,
			WorkspaceID:        "00000000-0000-4000-8000-000000000004",
			RelativePath:       "note.md",
			BeforeSHA256:       strings.Repeat("a", 64),
			SubmittedAt:        time.Now().UTC().Format(time.RFC3339Nano),
		},
	})
	if err != nil || out.Written != document.Committed {
		t.Fatal("the pending edit was not saved", out.Written, err)
	}
}

// refusedSuccessor closes the runtime and requires that nothing was published
// and that no successor is admitted over what it left.
func refusedSuccessor(t *testing.T, launch role.Launch, runtime *role.Runtime) {
	t.Helper()
	spent(t, launch, runtime)
	_ = runtime.Close()
	_ = role.Refused(t, role.Next(launch, "2"), "generation-2")
}

// A retirement over an owner that cannot settle answers unknown, publishes no
// handoff and leaves no successor.
func TestNativeRetirementOverAnUnsettledOwnerAdmitsNoSuccessor(t *testing.T) {
	role.Native(t)
	for name, fault := range map[string]func(*testing.T, role.Launch) context.Context{
		"an edit of the settings without an answer": func(t *testing.T, launch role.Launch) context.Context {
			pendEdit(t, launch)
			return context.Background()
		},
		// The drain reads the caller's context, which ends inside it.
		"processes that cannot be drained": func(t *testing.T, launch role.Launch) context.Context {
			probe := role.NewProbe(t, launch.Profile.Root)
			probe.Cancel = "process drain"
			return probe
		},
	} {
		t.Run(name, func(t *testing.T) {
			launch, runtime := serving(t)
			journal := journalBytes(t, launch)
			out := within(t, asked(t, fault(t, launch), runtime), 10*time.Second, "no answer")
			if out == nil || out.Status != "unknown" || out.Code != "NATIVE_RETIREMENT_UNKNOWN" || out.Data != nil {
				t.Fatal("answer", out)
			}
			if !bytes.Equal(journal, journalBytes(t, launch)) {
				t.Fatal("the Chat journal was retired")
			}
			refusedSuccessor(t, launch, runtime)
		})
	}
}

// A handoff that cannot be written after the journal was retired leaves the
// retirement unknown: the journal stays retired, nothing is committed and no
// successor is admitted.
func TestNativeRetirementFailedAfterTheJournalAdmitsNoSuccessor(t *testing.T) {
	role.Native(t)
	launch, runtime := serving(t)
	journal := journalBytes(t, launch)
	step := filepath.Join(launch.Profile.Root, "chat", "chat-handoff-0001.attempt")
	probe := role.NewProbe(t, launch.Profile.Root)
	probe.On, probe.Act = "journal replacement", func() {
		if err := os.WriteFile(step, []byte("{}"), 0o600); err != nil {
			t.Error(err)
		}
	}
	out := within(t, asked(t, probe, runtime), 10*time.Second, "no answer")
	if out == nil || out.Status != "unknown" || out.Code != "CHAT_HANDOFF_UNKNOWN" || out.Data != nil {
		t.Fatal("answer", out)
	}
	if bytes.Equal(journal, journalBytes(t, launch)) {
		t.Fatal("the Chat journal was not retired")
	}
	for name, again := range map[string]*envelope.Outcome{
		"second prepare": runtime.Prepare(t, "second-handoff"),
		"acknowledge":    runtime.Acknowledge(t, "handoff-1", strings.Repeat("a", 64)),
	} {
		if again.Status != "refused" || again.Code != "CHAT_HANDOFF_REFUSED" {
			t.Fatal(name, again)
		}
	}
	// The store is fenced, so that nothing publishes it again.
	requireHandoffNames(t, launch, 0, "chat-handoff-0001.attempt chat-handoff.unknown")
	_ = runtime.Close()
	_ = role.Refused(t, role.Next(launch, "2"), "generation-2")
}

type fixtureIDs func() string

func (f fixtureIDs) NewID() string {
	return f()
}
