//go:build unix

package startup_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// session is one composed core as the desktop talks to it: the real owners over
// a private state directory, with a tunnel adapter that never starts a client.
type session struct {
	t       *testing.T
	launch  nativeLaunch
	methods map[string]envelope.Method
	calls   int
}

func begin(t *testing.T) *session {
	t.Helper()
	launch := stateful(t, launchFixture(t, false))
	// The owner the desktop names, whose approval the settings writer publishes.
	launch.OwnerID = "owner-desktop"
	runtime, err := container.NewNativeRuntime(context.Background(), launch, "startup-connection", boot.BuildID)
	if err != nil {
		t.Fatal(err)
	}
	tunnel := container.Tunnel()
	runtime.Connect(tunnel)
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
		if err := tunnel.Close(); err != nil {
			t.Error(err)
		}
	})
	methods, err := runtime.Methods()
	if err != nil {
		t.Fatal(err)
	}
	return &session{t: t, launch: launch, methods: methods}
}

// send asks one method under an operation ID, over the connection ctx.
func (s *session) send(ctx context.Context, operation, method string, body any) *envelope.Outcome {
	s.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		s.t.Fatal(err)
	}
	outcome, err := s.methods[method].Handle(ctx, envelope.Request{OperationID: operation, Body: raw})
	if err != nil || outcome == nil {
		s.t.Fatal(method, outcome, err)
	}
	return outcome
}

// ask reads the answer of a method into the shape it promises.
func ask[Out any](s *session, method string, body any) Out {
	s.t.Helper()
	return over[Out](context.Background(), s, method, body)
}

func over[Out any](ctx context.Context, s *session, method string, body any) (out Out) {
	s.t.Helper()
	s.calls++
	operation := "operation-" + strconv.Itoa(s.calls)
	if method == "computer.connector.observe" {
		// A read consumes none.
		operation = ""
	}
	outcome := s.send(ctx, operation, method, body)
	if outcome.Status != "ok" {
		s.t.Fatal(method, outcome.Status, outcome.Code)
	}
	if err := json.Unmarshal(outcome.Data, &out); err != nil {
		s.t.Fatal(method, err)
	}
	return out
}

// shows reports a settings document that holds the text.
func shows(t *testing.T, state wire.SettingsDocumentState, text string) bool {
	t.Helper()
	document, err := base64.StdEncoding.DecodeString(code(state.Document))
	if err != nil || len(document) == 0 {
		t.Fatal(code(state.Error), err)
	}
	return bytes.Contains(document, []byte(text))
}

func code(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// push says what the desktop knows, which opens admission.
func (s *session) push(counter string, quit, agent bool) {
	s.t.Helper()
	home, temp := s.launch.Home, s.launch.Home
	applied := ask[wire.ComputerDesktopFactsResponse](s, "computer.desktop.facts", wire.ComputerDesktopFactsRequest{Counter: counter, Quit: quit, Agent: agent,
		Resources: &wire.ComputerDesktopResources{Executable: "/synthetic/farol", Directory: "/synthetic", Home: &home, Temp: &temp}})
	if !applied.Applied {
		s.t.Fatal("the push was not taken")
	}
}

func rename(name string) wire.ComputerAuthorityChange {
	return wire.ComputerAuthorityChange{Command: `{"kind":"computer.rename","name":"` + name + `"}`,
		Change: &wire.SettingsDocumentChange{Kind: "rename", Now: "2026-12-23T00:00:00.000Z", Input: `{"name":"` + name + `"}`}}
}

func TestAnAuthorityChangeIsMadeOnceAndRefusedUntilTheFactsAreKnown(t *testing.T) {
	s := begin(t)
	refused := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change", rename("Early"))
	if refused.Status != "refused" || code(refused.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" || shows(t, refused.State, "Early") {
		t.Fatal(refused.Status, code(refused.Code))
	}
	s.push("1", false, false)
	for name, body := range map[string]wire.ComputerAuthorityChange{
		"another change": {Command: `{"kind":"computer.rename","name":"X"}`, Change: &wire.SettingsDocumentChange{Kind: "commands", Now: "n", Input: `{"commands":"workspace"}`}},
		"another folder": {Command: `{"kind":"computer.update-access","workspaceId":"a","access":"read"}`,
			Change: &wire.SettingsDocumentChange{Kind: "access", Now: "n", Input: `{"workspaceId":"b","access":"read"}`}},
		"another right": {Command: `{"kind":"computer.update-commands","commands":"none"}`,
			Change: &wire.SettingsDocumentChange{Kind: "commands", Now: "n", Input: `{"commands":"workspace"}`}},
		"none":       {Command: `{"kind":"computer.rename","name":"X"}`},
		"no command": {Command: `[]`, Change: rename("X").Change},
		"no owner's": {Command: `{"kind":"connector.start"}`, Change: &wire.SettingsDocumentChange{Kind: "selectTunnel", Now: "n", Input: `{}`}},
	} {
		if got := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change", body); got.Status != "refused" || code(got.Code) != "SETTINGS_INPUT_INVALID" {
			t.Fatal(name, got.Status, code(got.Code))
		}
	}
	made := s.send(context.Background(), "rename", "computer.authority.change", rename("Desk"))
	var answer wire.ComputerAuthorityChanged
	if err := json.Unmarshal(made.Data, &answer); err != nil || answer.Status != "done" || answer.Stopped || answer.Recorded ||
		!shows(t, answer.State, `"Desk"`) {
		t.Fatal(string(made.Data), err)
	}
	if again := s.send(context.Background(), "rename", "computer.authority.change", rename("Twice")); again.Status != "unknown" || again.Code != "computer_authority_repeated" {
		t.Fatal(again.Status, again.Code)
	}
	folder := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change", wire.ComputerAuthorityChange{
		Command: `{"kind":"computer.add-workspace"}`, Add: &wire.ComputerAuthorityAdd{Picked: &wire.FolderPicked{Answer: "cancelled"}}})
	if folder.Status != "refused" || code(folder.Code) != "WORKSPACE_PICKER_CANCELLED" {
		t.Fatal(folder.Status, code(folder.Code))
	}
	unknown := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change", wire.ComputerAuthorityChange{
		Command: `{"kind":"computer.verify-workspace","workspaceId":"none"}`, Verify: &wire.ComputerAuthorityVerify{WorkspaceId: "none"}})
	if unknown.Status != "refused" {
		t.Fatal(unknown.Status, code(unknown.Code))
	}
}

func TestAHoldExcludesAChangeUntilItsReleaseOrTheEndOfItsConnection(t *testing.T) {
	s := begin(t)
	kind := func(kind string) wire.ComputerAuthorityHold { return wire.ComputerAuthorityHold{Kind: kind} }
	if early := ask[wire.ComputerAuthorityHeld](s, "computer.authority.hold", kind("check")); early.Status != "refused" || early.Id != nil {
		t.Fatal(early.Status, code(early.Id))
	}
	s.push("1", false, false)

	connection, end := context.WithCancel(context.Background())
	defer end()
	held := over[wire.ComputerAuthorityHeld](connection, s, "computer.authority.hold", kind("update"))
	if held.Status != "done" || held.Id == nil {
		t.Fatal(held.Status, code(held.Code))
	}
	denied := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change", rename("Held"))
	if denied.Status != "refused" || denied.Stopped || code(denied.HeldBy) != "authority-change" {
		t.Fatal(denied.Status, denied.Stopped, code(denied.HeldBy))
	}
	// Another connection gives nothing of it back.
	other, leave := context.WithCancel(context.Background())
	defer leave()
	release := wire.ComputerAuthorityRelease{Id: *held.Id}
	over[wire.ComputerAuthorityReleased](other, s, "computer.authority.release", release)
	if second := ask[wire.ComputerAuthorityHeld](s, "computer.authority.hold", kind("update")); second.Status != "refused" {
		t.Fatal(second.Status)
	}
	for range 2 {
		if released := over[wire.ComputerAuthorityReleased](connection, s, "computer.authority.release", release); released.Status != "done" {
			t.Fatal(released.Status)
		}
	}
	if made := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change", rename("Free")); made.Status != "done" {
		t.Fatal(made.Status, code(made.Code))
	}

	// The end of the holder's connection frees it.
	if held = over[wire.ComputerAuthorityHeld](connection, s, "computer.authority.hold", kind("update")); held.Status != "done" {
		t.Fatal(held.Status)
	}
	end()
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if made := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change", rename("Later")); made.Status == "done" {
			break
		} else if time.Now().After(until) {
			t.Fatal(made.Status, code(made.Code))
		}
	}
}

// The key, the folders, a change and a start ask one owner.
func TestOneReservationExcludesTheKeyTheFoldersAndAStart(t *testing.T) {
	s := begin(t)
	folder, secret := t.TempDir(), "marker-reserved-key-0123456789abcdef"
	key := func() string {
		answer := ask[wire.ComputerCustodyAnswer](s, "computer.custody.configure",
			wire.ComputerCustodyConfigure{TunnelId: "tunnel_" + strings.Repeat("b", 32), Key: &secret})
		return answer.Status + " " + code(answer.Code)
	}
	verify := func() string {
		answer := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change",
			wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"none"}`, Verify: &wire.ComputerAuthorityVerify{WorkspaceId: "none"}})
		return answer.Status + " " + code(answer.Code)
	}
	add := func() string {
		answer := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change",
			wire.ComputerAuthorityChange{Command: `{"kind":"computer.add-workspace"}`, Add: &wire.ComputerAuthorityAdd{Picked: &wire.FolderPicked{Answer: "chosen", Root: &folder}}})
		return answer.Status + " " + code(answer.Code)
	}
	const taken = "refused AUTHORITY_CHANGE_IN_PROGRESS"
	// Nobody said yet what the desktop knows, so nothing is admitted.
	if got := add(); got != taken {
		t.Fatal(got)
	}
	s.push("1", false, false)
	held := ask[wire.ComputerAuthorityHeld](s, "computer.authority.hold", wire.ComputerAuthorityHold{Kind: "update"})
	if held.Status != "done" || code(held.HandedOff) != "none" {
		t.Fatal(held.Status, code(held.Code))
	}
	for name, ask := range map[string]func() string{"the key": key, "a verification": verify, "an approval": add} {
		if got := ask(); got != taken {
			t.Error(name, got)
		}
	}
	if got := ask[wire.ComputerConnectorStarted](s, "computer.connector.start", wire.ComputerConnectorStart{Kind: "start"}); got.Status+" "+code(got.Code) != taken {
		t.Error("a start", got.Status, code(got.Code))
	}
	ask[wire.ComputerAuthorityReleased](s, "computer.authority.release", wire.ComputerAuthorityRelease{Id: *held.Id})
	if got := key(); got != "done " {
		t.Error("the key after the release", got)
	}
	if got := verify(); got == taken {
		t.Error("a verification after the release", got)
	}
}

// A check holds the connector's one task: the connection check under it goes on,
// a start and a change wait. Nobody gives it back, and the owner's Stop ends it.
func TestACheckHoldsTheConnectorUntilTheOwnersStop(t *testing.T) {
	s := begin(t)
	s.push("1", false, false)
	check := ask[wire.ComputerAuthorityHeld](s, "computer.authority.hold", wire.ComputerAuthorityHold{Kind: "check"})
	if check.Status != "done" || check.Id == nil {
		t.Fatal(check.Status, code(check.Code))
	}
	// The hold is no other task for the connection check: it is judged, and there
	// is no connector to check. Nothing of it is recorded.
	const attempt = "11111111-1111-4111-8111-111111111111"
	claims := func() *envelope.Outcome {
		return s.send(context.Background(), attempt, "computer.check.claim",
			wire.ComputerCheckClaimRequest{OperationId: attempt, Fingerprint: strings.Repeat("a", 64)})
	}
	unclaimed := func() {
		t.Helper()
		if got := claims(); got.Status != "refused" || got.Code != "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP" {
			t.Fatal(got.Status, got.Code)
		}
		seen := s.send(context.Background(), "", "computer.check.observe", wire.ComputerCheckObserveRequest{OperationId: attempt})
		if seen.Status != "refused" || seen.Code != "computer_connection_check_refused" {
			t.Fatal("a refused claim was recorded", seen.Status, seen.Code)
		}
	}
	unclaimed()
	blocked := func(want string) {
		t.Helper()
		got := ask[wire.ComputerConnectorStarted](s, "computer.connector.start", wire.ComputerConnectorStart{Kind: "start"})
		if got.Status != "refused" || (code(got.Code) == "CONNECTOR_ALREADY_RUNNING") != (want == "held") {
			t.Fatal(want, got.Status, code(got.Code))
		}
	}
	blocked("held")
	if got := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change", rename("Held")); got.Status != "refused" || code(got.Code) != "CONNECTOR_STOP_REQUIRED" {
		t.Fatal(got.Status, code(got.Code))
	}
	if got := ask[wire.ComputerConnectorStopped](s, "computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}); got.Status != "done" {
		t.Fatal(got.Status, code(got.Code))
	}
	blocked("free")
	unclaimed()
	if got := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change", rename("Free")); got.Status != "done" {
		t.Fatal(got.Status, code(got.Code))
	}
	// The late release of what was ended frees nothing of another.
	next := ask[wire.ComputerAuthorityHeld](s, "computer.authority.hold", wire.ComputerAuthorityHold{Kind: "check"})
	ask[wire.ComputerAuthorityReleased](s, "computer.authority.release", wire.ComputerAuthorityRelease{Id: *check.Id})
	blocked("held")
	ask[wire.ComputerAuthorityReleased](s, "computer.authority.release", wire.ComputerAuthorityRelease{Id: *next.Id})
	blocked("free")
}

// Every command of the owner that changes the authority is judged by Go over the
// slot of a check: only a right taken away ends the check, the rest wait.
func TestOnlyARightTakenAwayEndsACheck(t *testing.T) {
	const (
		folder  = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		failure = `"failure":"unreachable"`
		route   = `"workspaceId":"` + folder + `","transport":"codex-shared-proxy/v1","socketPath":"/synthetic/socket","expectedCodexHome":"/synthetic/home",` +
			`"projectId":"` + folder + `","projectRoot":"/synthetic","projectIdentity":{"device":"1","inode":"2"},"writerIdentity":{"device":"1","inode":"2"},` +
			`"gitCommonDirectory":"/synthetic/.git","execution":{"sandbox":"read-only","approvalPolicy":"on-request"},"harness":"codex",` +
			`"computerGeneration":1,"hostGeneration":1,"approvedAt":"2026-12-23T00:00:00.000Z","expiresAt":1798000000000`
	)
	change := func(command, kind, members string) wire.ComputerAuthorityChange {
		if members != "" {
			members = `,` + members
		}
		return wire.ComputerAuthorityChange{Command: `{"kind":"` + command + `"` + members + `}`,
			Change: &wire.SettingsDocumentChange{Kind: kind, Now: "2026-12-23T00:00:00.000Z", Input: `{` + strings.TrimPrefix(members, ",") + `}`}}
	}
	root, id := "/synthetic", folder
	waits := map[string]wire.ComputerAuthorityChange{
		"rename":       rename("Held"),
		"add":          {Command: `{"kind":"computer.add-workspace"}`, Add: &wire.ComputerAuthorityAdd{Picked: &wire.FolderPicked{Answer: "chosen", Root: &root}}},
		"verify":       {Command: `{"kind":"computer.verify-workspace","workspaceId":"` + folder + `"}`, Verify: &wire.ComputerAuthorityVerify{WorkspaceId: id}},
		"more access":  change("computer.update-access", "access", `"workspaceId":"`+folder+`","access":"write"`),
		"exclusions":   change("computer.update-exclusions", "exclude", `"workspaceId":"`+folder+`","excludedPaths":[]`),
		"history":      change("computer.update-git-history", "history", `"workspaceId":"`+folder+`","approved":true`),
		"commands":     change("computer.update-commands", "commands", `"commands":"none"`),
		"file policy":  change("computer.update-file-policy", "policy", `"filePolicy":"approved-roots-v1"`),
		"select":       change("host.select-codex", "codexHostFailure", failure),
		"discovered":   change("host.select-discovered-codex", "codexHostFailure", failure),
		"verify codex": change("host.verify-codex", "codexHostFailure", failure),
		"remove codex": change("host.remove-codex", "clearCodexHost", ""),
		"route":        change("host.configure-codex-tasks", "codexRoute", route),
		"clear route":  change("host.clear-codex-tasks", "clearCodexRoute", ""),
	}
	s := begin(t)
	s.push("1", false, false)
	check := func() wire.ComputerAuthorityHeld {
		return ask[wire.ComputerAuthorityHeld](s, "computer.authority.hold", wire.ComputerAuthorityHold{Kind: "check"})
	}
	if got := check(); got.Status != "done" {
		t.Fatal(got.Status, code(got.Code))
	}
	for name, body := range waits {
		if got := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change", body); got.Status != "refused" || code(got.Code) != "CONNECTOR_STOP_REQUIRED" {
			t.Error(name, got.Status, code(got.Code))
		}
	}
	if got := ask[wire.ComputerConnectorObserved](s, "computer.connector.observe", wire.ComputerConnectorObserve{After: "0", DeadlineMillis: soon()}); !got.Busy {
		t.Fatal("a refused change ended the check")
	}
	for name, body := range map[string]wire.ComputerAuthorityChange{
		"removal":     change("computer.remove-workspace", "remove", `"workspaceId":"`+folder+`"`),
		"less access": change("computer.update-access", "access", `"workspaceId":"`+folder+`","access":"read"`),
	} {
		if got := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change", body); code(got.Code) == "CONNECTOR_STOP_REQUIRED" {
			t.Error(name, got.Status, code(got.Code))
		}
		if got := check(); got.Status != "done" {
			t.Error(name, "left the check", got.Status, code(got.Code))
		}
	}
}

func TestAStartIsRefusedWhileNobodySaidWhatTheDesktopKnows(t *testing.T) {
	s := begin(t)
	start := wire.ComputerConnectorStart{Kind: "start"}
	if got := ask[wire.ComputerConnectorStarted](s, "computer.connector.start", start); got.Status != "refused" || code(got.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal(got.Status, code(got.Code))
	}
	s.push("1", false, false)
	for _, kind := range []string{"start", "repair"} {
		got := ask[wire.ComputerConnectorStarted](s, "computer.connector.start", wire.ComputerConnectorStart{Kind: kind})
		if got.Status != "refused" || got.Code == nil || *got.Code == "AUTHORITY_CHANGE_IN_PROGRESS" || got.Evidence != nil {
			t.Fatal(kind, got.Status, code(got.Code))
		}
	}
	s.push("2", true, false)
	if got := ask[wire.ComputerConnectorStarted](s, "computer.connector.start", start); got.Status != "refused" || code(got.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal(got.Status, code(got.Code))
	}
}

// A Stop whose end nobody confirmed restricts a start however long it stands.
// The owner's own Stop settles it, and a repair gets past it.
func TestAnUnconfirmedStopIsSettledByTheOwnersStopAlone(t *testing.T) {
	s := begin(t)
	s.push("1", false, false)
	start := func(kind string) string {
		got := ask[wire.ComputerConnectorStarted](s, "computer.connector.start", wire.ComputerConnectorStart{Kind: kind})
		return got.Status + " " + code(got.Code)
	}
	free := start("start")
	const unconfirmed = "refused CONNECTOR_STOP_UNCONFIRMED"
	if free == unconfirmed {
		t.Fatal("restricted before any Stop")
	}
	// Its deadline is over, so the Stop stands and nothing confirms it.
	past := "1"
	if got := ask[wire.ComputerConnectorStopped](s, "computer.connector.stop", wire.ComputerConnectorStop{Kind: "quit", DeadlineMillis: &past}); got.Status != "unknown" {
		t.Fatal(got.Status, code(got.Code))
	}
	for range 2 {
		if got := start("start"); got != unconfirmed {
			t.Fatal("a start over it", got)
		}
	}
	if got := start("repair"); got == unconfirmed {
		t.Fatal("a repair is held back", got)
	}
	if got := ask[wire.ComputerConnectorStopped](s, "computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}); got.Status != "done" {
		t.Fatal(got.Status, code(got.Code))
	}
	if got := start("start"); got != free {
		t.Fatal("still restricted after the owner's Stop", got)
	}
}

func TestAStopAnswersItsKind(t *testing.T) {
	s := begin(t)
	s.push("1", false, false)
	later := soon()
	for _, body := range []wire.ComputerConnectorStop{{Kind: "owner"}, {Kind: "update"}, {Kind: "quit", DeadlineMillis: &later}} {
		got := ask[wire.ComputerConnectorStopped](s, "computer.connector.stop", body)
		if got.Status != "done" || (got.Drain != nil) != (body.Kind == "update") || (code(got.HandedOff) == "none") != (body.Kind == "update") {
			t.Fatal(body.Kind, got.Status, code(got.Code), code(got.Drain))
		}
	}
	// A deadline that is over refuses no Stop: it only leaves nothing confirmed.
	past := "1"
	if got := ask[wire.ComputerConnectorStopped](s, "computer.connector.stop", wire.ComputerConnectorStop{Kind: "quit", DeadlineMillis: &past}); got.Status != "unknown" ||
		code(got.Code) != "CONNECTOR_STOP_UNCONFIRMED" {
		t.Fatal(got.Status, code(got.Code))
	}
}

// The key is asked for once and kept in its own file alone: no answer, no log
// and no other file of the core repeats it.
func TestSavingAndConnectingSavesTheKeyOnceAndStartsUnderTheSameHold(t *testing.T) {
	s := begin(t)
	const key = "marker-runtime-key-0123456789abcdef"
	tunnel := "tunnel_" + strings.Repeat("a", 32)
	marked := key
	body := wire.ComputerConnectorConnect{TunnelId: tunnel, Key: &marked}
	early := s.send(context.Background(), "early", "computer.connector.connect", body)
	if !bytes.Contains(early.Data, []byte(`"credential-admission"`)) || !bytes.Contains(early.Data, []byte(`"refused"`)) {
		t.Fatal(string(early.Data))
	}
	s.push("1", false, false)
	made := s.send(context.Background(), "connect", "computer.connector.connect", body)
	var got wire.ComputerConnectorConnected
	if err := json.Unmarshal(made.Data, &got); err != nil {
		t.Fatal(err)
	}
	// Nothing was chosen to connect with, so the start behind the key refuses.
	if got.Step != "connection" || got.Status != "refused" || !shows(t, got.State, tunnel) {
		t.Fatal(got.Step, got.Status, code(got.Code))
	}
	repeated := s.send(context.Background(), "connect", "computer.connector.connect", body)
	if repeated.Status != "unknown" || repeated.Code != "computer_connection_repeated" {
		t.Fatal(repeated.Status, repeated.Code)
	}
	seen := s.send(context.Background(), "", "computer.connector.observe", wire.ComputerConnectorObserve{After: "0", DeadlineMillis: soon()})
	for _, answer := range []*envelope.Outcome{early, made, repeated, seen} {
		if carries(answer.Data, key) || strings.Contains(answer.Code, key) {
			t.Fatal("an answer carries the key")
		}
	}
	kept := 0
	err := filepath.WalkDir(s.launch.Profile.Root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err == nil && bytes.Contains(raw, []byte(key)) {
			kept++
			if filepath.Base(path) != "control-plane-api-key" {
				t.Error("the key is also in", path)
			}
		}
		return err
	})
	if err != nil || kept != 1 {
		t.Fatal(kept, err)
	}
}

// carries reports the key in an answer, also inside the document it encodes.
func carries(answer []byte, key string) bool {
	var held struct{ State wire.SettingsDocumentState }
	_ = json.Unmarshal(answer, &held)
	document, _ := base64.StdEncoding.DecodeString(code(held.State.Document))
	return bytes.Contains(answer, []byte(key)) || bytes.Contains(document, []byte(key))
}

func soon() string { return strconv.FormatInt(time.Now().Add(5*time.Second).UnixMilli(), 10) }

func TestAnObservationWaitsForNews(t *testing.T) {
	s := begin(t)
	s.push("1", false, false)
	first := ask[wire.ComputerConnectorObserved](s, "computer.connector.observe", wire.ComputerConnectorObserve{After: "0", DeadlineMillis: soon()})
	if first.Sequence == "0" || first.Running || first.Unresolved || first.Busy || first.Reserved || len(first.Reports) != 0 {
		t.Fatalf("%+v", first)
	}
	next := make(chan wire.ComputerConnectorObserved, 1)
	go func() {
		raw, _ := json.Marshal(wire.ComputerConnectorObserve{After: first.Sequence, DeadlineMillis: soon()})
		var seen wire.ComputerConnectorObserved
		if outcome, err := s.methods["computer.connector.observe"].Handle(context.Background(), envelope.Request{Body: raw}); err == nil {
			_ = json.Unmarshal(outcome.Data, &seen)
		}
		next <- seen
	}()
	held := ask[wire.ComputerAuthorityHeld](s, "computer.authority.hold", wire.ComputerAuthorityHold{Kind: "check"})
	if seen := <-next; held.Status != "done" || !seen.Busy || seen.Sequence == first.Sequence {
		t.Fatalf("%s %+v", held.Status, seen)
	}
}

func TestEveryEventOfTheHostIsTaken(t *testing.T) {
	s := begin(t)
	for _, kind := range []string{"sleep", "wake", "network", "sample"} {
		if got := ask[wire.ComputerConnectorSignalled](s, "computer.connector.signal", wire.ComputerConnectorSignal{Kind: kind}); got.Status != "done" {
			t.Fatal(kind, got.Status)
		}
	}
	if odd := s.send(context.Background(), "odd", "computer.connector.signal", wire.ComputerConnectorSignal{Kind: "reboot"}); odd.Status == "ok" {
		t.Fatal(odd.Status)
	}
}

func TestTheLaunchIsRefusedUntilTheFactsAreKnownAndIsNotSpentByThat(t *testing.T) {
	s := begin(t)
	launch := wire.ComputerResumeSignal{Kind: "launch", Launch: &wire.ComputerResumeLaunch{Environment: "production", BuildEnvironment: "production", PreviousRunClean: true, Settled: true}}
	if early := ask[wire.ComputerResumeSignalled](s, "computer.resume.signal", launch); early.Status != "refused" || early.Outcome != nil {
		t.Fatal(early.Status, code(early.Outcome))
	}
	s.push("1", false, false)
	// A first run has nothing to resume.
	if got := ask[wire.ComputerResumeSignalled](s, "computer.resume.signal", launch); got.Status != "done" || code(got.Outcome) != "skipped" {
		t.Fatal(got.Status, code(got.Code), code(got.Outcome))
	}
	unknown := "drain"
	for _, body := range []wire.ComputerResumeSignal{{Kind: "answered"}, {Kind: "supersede"}, {Kind: "calledoff", Drain: &unknown}, {Kind: "close"}} {
		got := ask[wire.ComputerResumeSignalled](s, "computer.resume.signal", body)
		if got.Status != "done" || (body.Kind == "calledoff") != (code(got.Outcome) == "skipped") {
			t.Fatal(body.Kind, got.Status, code(got.Code), code(got.Outcome))
		}
	}
	// A kind without its own members, and one with another's, is refused.
	for _, body := range []wire.ComputerResumeSignal{{Kind: "launch"}, {Kind: "calledoff"}, {Kind: "close", Drain: &unknown}} {
		if got := ask[wire.ComputerResumeSignalled](s, "computer.resume.signal", body); got.Status != "refused" || code(got.Code) != "SETTINGS_INPUT_INVALID" {
			t.Fatal(body.Kind, got.Status, code(got.Code))
		}
	}
}
