//go:build darwin || linux

package retirement_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/role"
)

// serving is a first run that published its settings document, so that a
// retirement has a publication to end and a settings owner to freeze.
func serving(t *testing.T) (role.Launch, *role.Runtime) {
	t.Helper()
	launch := role.Stateful(t, role.Mutable(t, role.First(t)))
	runtime := role.Start(t, launch, role.Generation)
	published := role.Data[wire.SettingsDocumentAnswer](t, runtime.Call(t, "computer.settings.document.publish", "publish-1", wire.Empty{}))
	if published.Status != "done" || published.State.Publication == nil {
		t.Fatalf("published: %+v", published)
	}
	return launch, runtime
}

func journalBytes(t *testing.T, launch role.Launch) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// spent requires that the one attempt stays claimed, that nothing of it can be
// acknowledged and that no handoff step is on disk.
func spent(t *testing.T, launch role.Launch, runtime *role.Runtime) {
	t.Helper()
	for name, out := range map[string]*envelope.Outcome{
		"second prepare": runtime.Prepare(t, "second-handoff"),
		"acknowledge":    runtime.Acknowledge(t, "handoff-1", strings.Repeat("a", 64)),
	} {
		if out.Status != "refused" || out.Code != "CHAT_HANDOFF_REFUSED" {
			t.Fatal(name, out)
		}
	}
	requireHandoffNames(t, launch, 0, "")
}

// asked is one prepare under way with the context of its caller.
func asked(t *testing.T, ctx context.Context, runtime *role.Runtime) <-chan *envelope.Outcome {
	t.Helper()
	answer := make(chan *envelope.Outcome, 1)
	go func() {
		out, err := runtime.Ask(ctx, "core.retirement.prepare", "pending-prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-1"})
		if err != nil {
			t.Error(err)
		}
		answer <- out
	}()
	return answer
}

// within waits for one value.
func within[T any](t *testing.T, values <-chan T, wait time.Duration, what string) (value T) {
	t.Helper()
	select {
	case value = <-values:
	case <-time.After(wait):
		t.Fatal(what)
	}
	return value
}

// unheld reports whether nobody holds the lock of a claim file.
func unheld(t *testing.T, path string) bool {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

// A failed step in the middle of the freeze sequence ends it: no later owner is
// frozen, nothing is published and Close still releases every resource. The
// retirement and the fresh-session close share that sequence. The Settings
// freeze is its middle step, whose read of the document is cut off here.
func TestNativeRetirementFailedMiddleStepPublishesNothingAndCloseReleasesEverything(t *testing.T) {
	role.Native(t)
	_, first := serving(t) // The first runtime of a process keeps descriptors of its own.
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	for _, route := range []struct {
		name, method, code string
		body               any
	}{
		{"retirement", "core.retirement.prepare", "NATIVE_RETIREMENT_UNKNOWN", wire.CoreRetirementPrepare{HandoffId: "handoff-1"}},
		{"fresh-close", "core.fresh.close", "FRESH_SESSION_DRAIN_UNCONFIRMED", wire.Empty{}},
	} {
		t.Run(route.name, func(t *testing.T) {
			fresh := route.name == "fresh-close"
			launch := role.Stateful(t, role.Mutable(t, role.First(t)))
			if fresh {
				launch.StartupMode = "fresh"
			}
			before := role.Descriptors()
			runtime := role.Start(t, launch, role.Generation)
			published := role.Data[wire.SettingsDocumentAnswer](t, runtime.Call(t, "computer.settings.document.publish", "publish-1", wire.Empty{}))
			if published.State.Publication == nil {
				t.Fatalf("published: %+v", published)
			}
			chat := filepath.Join(launch.Profile.Root, "chat")
			if fresh {
				found, err := filepath.Glob(filepath.Join(launch.Profile.Root, "chat", "fresh-*", "chat"))
				if err != nil || len(found) != 1 {
					t.Fatal("the session's own Chat root", found, err)
				}
				chat = found[0]
			}
			journal, err := os.ReadFile(filepath.Join(chat, "chat-lifecycle.json"))
			if err != nil {
				t.Fatal(err)
			}
			probe := role.NewProbe(t, launch.Profile.Root)
			probe.Cancel = "settings freeze"
			out, err := runtime.Ask(probe, route.method, "failed-step", route.body)
			if err != nil || out == nil || out.Status != "unknown" || out.Code != route.code || out.Data != nil {
				t.Fatal("failed step answer", out, err)
			}
			// The steps before the failed one ran.
			if again := runtime.Call(t, "computer.settings.document.publish", "publish-2", wire.Empty{}); again.Status == "ok" &&
				role.Data[wire.SettingsDocumentAnswer](t, again).State.Publication != nil {
				t.Fatal("a publication was made after the freeze")
			}
			if !fresh {
				if read := runtime.Call(t, "chat.history.list", "", wire.ChatHistoryListRequest{}); read.Status == "ok" {
					t.Fatal("the history reader stayed open")
				}
			}
			// No step after it ran.
			polled := runtime.Call(t, "chat.browser.next", "", wire.BrowserNext{DeadlineMillis: envelope.Decimal(uint64(time.Now().Add(20 * time.Millisecond).UnixMilli()))})
			if polled.Status != "ok" {
				t.Fatal("browser polling was quiesced", polled)
			}
			if after, err := os.ReadFile(filepath.Join(chat, "chat-lifecycle.json")); err != nil || !bytes.Equal(journal, after) {
				t.Fatal("the Chat journal was retired", err)
			}
			if !fresh {
				spent(t, launch, runtime)
			}
			if err := runtime.Close(); err != nil {
				t.Fatal("close after the failed step", err)
			}
			if leaked := role.Opened(before); len(leaked) != 0 {
				t.Fatalf("descriptors left open %v", leaked)
			}
		})
	}
}

// A prepare that failed in its freeze closed the publication for good: none is
// made after it, and neither the prepare nor an acknowledgement is admitted.
func TestRetirementPublicationPrepareClosesBeforeLaterSnapshotFailure(t *testing.T) {
	launch, runtime := serving(t)
	probe := role.NewProbe(t, launch.Profile.Root)
	probe.Cancel = "settings freeze"
	if out := within(t, asked(t, probe, runtime), 10*time.Second, "no answer"); out == nil || out.Status != "unknown" {
		t.Fatal("failed prepare", out)
	}
	for _, operation := range []string{"publish-after", "publish-again"} {
		if out := runtime.Call(t, "computer.settings.document.publish", operation, wire.Empty{}); out.Status == "ok" &&
			role.Data[wire.SettingsDocumentAnswer](t, out).State.Publication != nil {
			t.Fatal("a failed prepare reopened publication", string(out.Data))
		}
	}
	spent(t, launch, runtime)
}

// Close takes no part in the retirement gate: it finishes while a prepare is
// blocked in Settings delivery. Releasing that freeze afterwards, even with a
// successful read, publishes nothing and starts no second attempt.
func TestNativeRuntimeCloseDuringABlockedSettingsFreezePublishesNothing(t *testing.T) {
	role.Native(t)
	launch, runtime := serving(t)
	journal := journalBytes(t, launch)
	closedAround(t, launch, runtime, "")
	if !bytes.Equal(journal, journalBytes(t, launch)) {
		t.Fatal("the Chat journal changed after close")
	}
	spent(t, launch, runtime)
	_ = role.Refused(t, role.Next(launch, "2"), "generation-2")
}

// The same prepare keeps the one attempt when its freeze then fails.
func TestRuntimeCloseDoesNotWaitForAPendingPrepare(t *testing.T) {
	launch, runtime := serving(t)
	closedAround(t, launch, runtime, "settings freeze")
	spent(t, launch, runtime)
}

// closedAround closes the runtime while a prepare is held in the Settings
// freeze, then releases it, where failed names that step with a cut off read.
func closedAround(t *testing.T, launch role.Launch, runtime *role.Runtime, failed string) {
	t.Helper()
	entered, proceed := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(proceed) })
	defer release()
	probe := role.NewProbe(t, launch.Profile.Root)
	probe.Cancel = failed
	probe.On, probe.Act = "settings freeze", func() { close(entered); <-proceed }
	prepared := asked(t, probe, runtime)
	_ = within(t, entered, 5*time.Second, "prepare did not reach its freeze")
	done := make(chan error, 1)
	go func() { done <- runtime.Close() }()
	if err := within(t, done, 10*time.Second, "close waited for the pending prepare"); err != nil {
		t.Error(err)
	}
	select {
	case out := <-prepared:
		t.Fatal("prepare ended before its freeze", out)
	default:
	}
	release()
	if out := within(t, prepared, 10*time.Second, "the released prepare did not answer"); out == nil || out.Status != "unknown" || out.Data != nil {
		t.Fatal("freeze released after close", out)
	}
}

// Close cannot release the journal that the Chat retirement is replacing: it
// waits for the replacement, which then stays durable, while the handoff of
// the closed runtime is never published.
func TestNativeRuntimeCloseWaitsForTheJournalReplacement(t *testing.T) {
	role.Native(t)
	launch := role.Mutable(t, role.First(t))
	runtime := role.Start(t, launch, role.Generation)
	journal := journalBytes(t, launch)
	entered, proceed := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(proceed) })
	defer release()
	probe := role.NewProbe(t, launch.Profile.Root)
	probe.On, probe.Act = "journal replacement", func() { close(entered); <-proceed }
	prepared := asked(t, probe, runtime)
	_ = within(t, entered, 5*time.Second, "prepare did not reach the replacement")
	done := make(chan error, 1)
	go func() { done <- runtime.Close() }()
	// The result store gives up its claim in the step before the journal.
	deadline := time.Now().Add(5 * time.Second)
	for !unheld(t, filepath.Join(launch.Profile.Root, "chat", "chat-results", "chat-results.claim")) {
		if time.Now().After(deadline) {
			t.Fatal("close did not reach the journal")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatal("close passed a journal that is being replaced", err)
	case <-time.After(100 * time.Millisecond):
	}
	if unheld(t, filepath.Join(launch.Profile.Root, "computer", "computer-access.lock")) {
		t.Fatal("an owner after the journal was released first")
	}
	if !bytes.Equal(journal, journalBytes(t, launch)) {
		t.Fatal("the journal was replaced before the release")
	}
	release()
	if err := within(t, done, 10*time.Second, "close did not finish"); err != nil {
		t.Error(err)
	}
	if out := within(t, prepared, 10*time.Second, "the released prepare did not answer"); out == nil || out.Status != "unknown" || out.Data != nil {
		t.Fatal("prepare across close", out)
	}
	if bytes.Equal(journal, journalBytes(t, launch)) {
		t.Fatal("the durable retirement was lost")
	}
	spent(t, launch, runtime)
	_ = role.Refused(t, role.Next(launch, "2"), "generation-2")
}

// A journal that cannot be replaced ends the sequence before any handoff
// publication, and the retirement is not tried again.
func TestRetirementLostJournalRetirementPublishesNothing(t *testing.T) {
	launch := role.First(t)
	runtime, err := role.Open(context.Background(), launch, role.Generation)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	journal := journalBytes(t, launch)
	refuse, allow := creationRefusal(filepath.Join(launch.Profile.Root, "chat"))
	t.Cleanup(func() {
		if err := allow(); err != nil {
			t.Error("restore the Chat directory:", err)
		}
	})
	if err := refuse(); err != nil {
		t.Fatal(err)
	}
	if out := runtime.Prepare(t, "handoff-1"); out.Status != "unknown" || out.Code != "NATIVE_RETIREMENT_UNKNOWN" {
		t.Fatal("lost journal retirement", out)
	}
	polled := runtime.Call(t, "chat.browser.next", "", wire.BrowserNext{DeadlineMillis: envelope.Decimal(uint64(time.Now().Add(20 * time.Millisecond).UnixMilli()))})
	if polled.Status != "ok" {
		t.Fatal("a later step ran", polled)
	}
	if err := allow(); err != nil {
		t.Fatal(err)
	}
	spent(t, launch, runtime)
	if !bytes.Equal(journal, journalBytes(t, launch)) {
		t.Fatal("the retirement was tried again")
	}
	// The close says that the retirement is not settled.
	if err := runtime.Close(); err == nil || err.Error() != "CHAT_LIFECYCLE_UNSETTLED" {
		t.Fatal("close", err)
	}
}

// Both routes await a reciprocal desktop capability, so both stay concurrent. A
// malformed request or one without an operation identity claims nothing.
func TestRetirementRoutesAreConcurrentAndRefuseMalformedRequestsUnclaimed(t *testing.T) {
	launch := role.First(t)
	runtime := role.Start(t, launch, role.Generation)
	journal := journalBytes(t, launch)
	routes := 0
	for name := range runtime.Methods() {
		if strings.HasPrefix(name, "core.") {
			routes++
		}
	}
	if routes != 2 {
		t.Fatal("retirement routes", routes)
	}
	for name, body := range map[string]string{
		"core.retirement.prepare": `{"handoffId":"handoff-1"}`,
		"core.retirement.ack":     `{"handoffId":"handoff-1","receiptDigest":"` + strings.Repeat("a", 64) + `"}`,
	} {
		method := runtime.Methods()[name]
		if !method.Concurrent {
			t.Fatal(name, "is serialized")
		}
		for _, request := range []envelope.Request{
			{Body: []byte(body)},
			{OperationID: "operation", Body: []byte(`{}`)},
			{OperationID: "operation", Body: []byte(body[:len(body)-1] + `,"handoffId":"handoff-2"}`)},
			{OperationID: "operation", Body: []byte(body[:len(body)-1] + `,"extra":true}`)},
		} {
			out, err := method.Handle(context.Background(), request)
			if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal(name, string(request.Body), out, err)
			}
		}
	}
	if !bytes.Equal(journal, journalBytes(t, launch)) {
		t.Fatal("a malformed request reached the freeze")
	}
	// The one attempt is still unclaimed: a well-formed prepare reaches it.
	if out := runtime.Prepare(t, "handoff-1"); out.Status != "ok" {
		t.Fatal("a malformed request claimed the retirement", out)
	}
}

// shownState is what the window is shown now.
func shownState(t *testing.T, runtime *role.Runtime) wire.SettingsDocumentState {
	t.Helper()
	return role.Data[wire.SettingsDocumentState](t, runtime.Call(t, "computer.settings.document.next", "",
		wire.SettingsDocumentNext{After: "0", DeadlineMillis: envelope.Decimal(uint64(time.Now().Add(time.Second).UnixMilli()))}))
}

// restored waits until no restore of the settings is under way. A restore that
// was admitted beside a caller is a goroutine of StartRestore from before that
// caller was answered until what came of it is shown.
func restored(t *testing.T) {
	t.Helper()
	admitting := runtime.FuncForPC(reflect.ValueOf((*settingscap.Capability).StartRestore).Pointer()).Name()
	stacks := make([]byte, 1<<22)
	for deadline := time.Now().Add(10 * time.Second); bytes.Contains(stacks[:runtime.Stack(stacks, true)], []byte(admitting)); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a restore did not end")
		}
	}
}

// Retirement closes the publication before it quiets the document. An owed
// approval must not be tried in between: a publication that is refused there
// would lose the writer.
func TestNativeRetirementPublishesNoOwedApproval(t *testing.T) {
	role.Native(t)
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	launch, runtime := owedApproval(t)
	probe := role.NewProbe(t, launch.Profile.Root)
	probe.Cancel = "settings freeze"
	out, err := runtime.Ask(probe, "core.retirement.prepare", "prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-1"})
	// The publication is closed by then and the document is not yet quieted:
	// the step between the two is the one cut off.
	if err != nil || out == nil || out.Status != "unknown" || out.Code != "NATIVE_RETIREMENT_UNKNOWN" || out.Data != nil {
		t.Fatal("the retirement was not cut off", out, err)
	}
	if !slices.Contains(probe.Trace, "settings freeze") {
		t.Fatal("the retirement did not reach the settings freeze", probe.Trace)
	}
	// Asking for the state is what starts an owed publication.
	shownState(t, runtime)
	restored(t)
	shown := shownState(t, runtime)
	if shown.Served != "none" || shown.Error != nil {
		t.Fatal("tried in the gap of a retirement", shown.Served, shown.Error)
	}
}

// owedApproval is a run with one published folder and a write that the disk
// refused after the approval was withdrawn for it.
func owedApproval(t *testing.T) (role.Launch, *role.Runtime) {
	t.Helper()
	launch := role.Stateful(t, role.Mutable(t, role.First(t)))
	folder := filepath.Join(role.Directory(t), "work")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	runtime := role.Start(t, launch, role.Generation)
	// The authority is refused until the desktop said what only it knows.
	if pushed := runtime.Call(t, "computer.desktop.facts", "facts", wire.ComputerDesktopFactsRequest{Counter: "1"}); pushed.Status != "ok" {
		t.Fatal(pushed)
	}
	identity, err := folderrepo.Roots{}.Identity(folder)
	if err != nil {
		t.Fatal(err)
	}
	label := "Work"
	added := role.Data[wire.ComputerAuthorityChanged](t, runtime.Call(t, "computer.authority.change", "add", wire.ComputerAuthorityChange{
		Command: `{"kind":"computer.add-workspace"}`, Add: &wire.ComputerAuthorityAdd{Picked: &wire.FolderPicked{Answer: "chosen", Root: &folder, Label: &label,
			Identity: &wire.FolderRootIdentity{Device: identity.Device, Inode: identity.Inode}}}}))
	if added.Status != "done" || added.State.Served != "granted" {
		t.Fatal("not published", added.Status, added.Code, added.State.Served)
	}
	document, err := base64.StdEncoding.DecodeString(*added.State.Document)
	if err != nil {
		t.Fatal(err)
	}
	saved := struct {
		Computer struct {
			Workspaces []struct {
				WorkspaceID string `json:"workspaceId"`
			}
		} `json:"computer"`
	}{}
	if err := json.Unmarshal(document, &saved); err != nil || len(saved.Computer.Workspaces) != 1 {
		t.Fatal(string(document), err)
	}
	id := saved.Computer.Workspaces[0].WorkspaceID
	if err := os.Chmod(launch.StateDirectory, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(launch.StateDirectory, 0o700) })
	refused := role.Data[wire.ComputerAuthorityChanged](t, runtime.Call(t, "computer.authority.change", "write", wire.ComputerAuthorityChange{
		Command: `{"kind":"computer.update-access","workspaceId":"` + id + `","access":"write"}`,
		Change:  &wire.SettingsDocumentChange{Kind: "access", Now: "2026-12-23T00:00:00.000Z", Input: `{"workspaceId":"` + id + `","access":"write"}`}}))
	if err := os.Chmod(launch.StateDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	if refused.Status != "refused" || refused.State.Served != "none" {
		t.Fatal("not withdrawn", refused.Status, refused.Code, refused.State.Served)
	}
	return launch, runtime
}
