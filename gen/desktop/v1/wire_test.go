package desktop

import (
	"encoding/json"
	"maps"
	"os"
	"strings"
	"testing"
)

func TestIntegerJSONValueSpellings(t *testing.T) {
	for _, number := range []string{"1", "1.0", "1e0", "10e-1", "1.00000000000000001", "0.99999999999999999"} {
		raw := []byte(`{"protocolMajor":` + number + `,"protocolMinor":0.0,"buildId":"build","profileId":"test"}`)
		if err := Validate("Handshake", raw); err != nil {
			t.Fatalf("%s: %v", number, err)
		}
		var hello Handshake
		if err := json.Unmarshal(raw, &hello); err != nil || hello.ProtocolMajor != 1 || hello.ProtocolMinor != 0 {
			t.Fatalf("typed %s: %+v %v", number, hello, err)
		}
	}
	for _, number := range []string{"1.5", "-1", "4294967296", "1e1000"} {
		raw := []byte(`{"protocolMajor":` + number + `,"protocolMinor":0,"buildId":"build","profileId":"test"}`)
		var hello Handshake
		if Validate("Handshake", raw) == nil || json.Unmarshal(raw, &hello) == nil {
			t.Fatalf("admitted %s", number)
		}
	}
	for _, number := range []string{"-32600", "-32600.0", "-3.26e4"} {
		raw := []byte(`{"code":` + number + `,"message":"invalid request"}`)
		var fault Fault
		if Validate("Fault", raw) != nil || json.Unmarshal(raw, &fault) != nil || fault.Code != -32600 {
			t.Fatalf("fault %s: %+v", number, fault)
		}
	}
}

func TestTimestampGrammar(t *testing.T) {
	for _, value := range []string{"0001-01-01T00:00:00Z", "2024-02-29T12:00:00Z", "2026-10-02T12:00:00.1Z", "2026-10-02T12:00:00.123456789Z"} {
		raw, _ := json.Marshal(value)
		if err := Validate("utc", raw); err != nil {
			t.Fatalf("valid %q: %v", value, err)
		}
	}
	for _, value := range []string{"0000-01-01T00:00:00Z", "2023-02-29T12:00:00Z", "2026-10-02T12:00:00.1234567890Z", "2026-10-02T12:00:00,1Z", "2026-10-02T12:00:00.Z", "2026-10-02T12:00:00+00:00", "2026-10-02T12:00:00Z\n"} {
		raw, _ := json.Marshal(value)
		if Validate("utc", raw) == nil {
			t.Fatalf("invalid %q admitted", value)
		}
	}
}

func TestMethodAdvertisementsRemainClosedAndBounded(t *testing.T) {
	methods := MethodNames()
	if len(methods) <= 64 {
		t.Fatal("fixture must exercise expanded method catalogue")
	}
	raw, _ := json.Marshal(methods)
	if Validate("method[]", raw) != nil {
		t.Fatal("registered methods refused")
	}
	for _, values := range [][]string{append(append([]string{}, methods...), methods[0]), {"computer.unknown"}, make([]string, 129)} {
		raw, _ = json.Marshal(values)
		if Validate("method[]", raw) == nil {
			t.Fatal("invalid advertisement accepted")
		}
	}
	values := make([]string, 65)
	for i := range values {
		values[i] = "workspace"
	}
	raw, _ = json.Marshal(values)
	if Validate("text[]", raw) == nil {
		t.Fatal("workspace ID bound expanded")
	}
}

func TestConnectorEditDeclaredArrayLimitDoesNotWidenOtherArrays(t *testing.T) {
	for _, count := range []int{0, 128, 129, 256, 257} {
		edits := make([]ComputerTextEdit, count)
		for i := range edits {
			edits[i] = ComputerTextEdit{OldText: "old", NewText: "new"}
		}
		request := ComputerConnectorEdit{Execution: ComputerConnectorExecution{OwnerId: "owner", SessionId: "session", TaskId: "task", TaskEpoch: "1", ParticipantId: "participant", TurnId: "turn", Generation: "1"}, CallId: "call", WorkspaceId: "workspace", RelativePath: "note.md", ExpectedSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Edits: edits}
		raw, _ := json.Marshal(request)
		if (Validate("ComputerConnectorEdit", raw) == nil) != (count > 0 && count <= 256) {
			t.Fatalf("declared field bound at %d", count)
		}
		raw, _ = json.Marshal(edits)
		if (Validate("ComputerTextEdit[]", raw) == nil) != (count <= 128) {
			t.Fatalf("undeclared array bound widened at %d", count)
		}
	}
	// The custom field path must preserve the same depth bound as every array.
	if valid("ComputerConnectorEdit", map[string]interface{}{"execution": map[string]interface{}{}, "edits": []interface{}{}}, 32) {
		t.Fatal("declared array bypassed depth bound")
	}
}

func browserObservationFixture(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../../../tests/fixtures/desktop/browser-observation.json")
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	return value
}
func TestBrowserWireLogicalIdentityAndLosslessCounters(t *testing.T) {
	value := browserObservationFixture(t)
	raw, _ := json.Marshal(value)
	if err := Validate("BrowserObserved", raw); err != nil {
		t.Fatal(err)
	}
	var observed BrowserObserved
	if err := json.Unmarshal(raw, &observed); err != nil {
		t.Fatal(err)
	}
	if observed.Events[0].Sequence != "9007199254740993" || observed.Events[0].Binding.Lease.Identity.TurnGeneration != "18446744073709551615" {
		t.Fatal("lossy identity")
	}
	if !RequiresOperationID("chat.browser.reply") || RequiresOperationID("chat.browser.next") {
		t.Fatal("wrong dispatch classification")
	}
}
func TestBrowserWireRejectsBoundaryCorruption(t *testing.T) {
	for _, kind := range []string{"string-flag", "unknown-field", "lossy-counter", "wrong-kind", "wrong-slot", "too-many"} {
		t.Run(kind, func(t *testing.T) {
			value := browserObservationFixture(t)
			events := value["events"].([]any)
			event := events[0].(map[string]any)
			binding := event["binding"].(map[string]any)
			switch kind {
			case "string-flag":
				value["gap"] = "false"
			case "unknown-field":
				binding["authority"] = true
			case "lossy-counter":
				event["sequence"] = 9007199254740993
			case "wrong-kind":
				event["kind"] = "eval"
			case "wrong-slot":
				binding["lease"].(map[string]any)["slotOrdinal"] = 0
			case "too-many":
				out := make([]any, 129)
				for i := range out {
					out[i] = event
				}
				value["events"] = out
			}
			raw, _ := json.Marshal(value)
			if Validate("BrowserObserved", raw) == nil {
				t.Fatal("invalid browser data accepted")
			}
		})
	}
}

func TestBrowserAccountObservationSharedFixture(t *testing.T) {
	raw, err := os.ReadFile("../../../tests/fixtures/desktop/browser-account-observation.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = Validate("BrowserAccountObservation", raw); err != nil {
		t.Fatal(err)
	}
	var snapshot BrowserAccountObservation
	if err = json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.State != "observed" || snapshot.Source != "provider-session-v1" || snapshot.PrincipalKey != strings.Repeat("c", 64) || snapshot.ObservedAtMillis != "1000" || snapshot.ExpiresAtMillis != "60000" {
		t.Fatal("snapshot values changed")
	}
	for field, value := range map[string]any{"accountId": "configured-is-not-observed", "principalKey": "user@example.invalid", "source": "configured", "state": "unknown", "accessToken": "private-boundary-canary", "observedAtMillis": 1000, "expiresAtMillis": "01"} {
		t.Run(field, func(t *testing.T) {
			var malformed map[string]any
			if err := json.Unmarshal(raw, &malformed); err != nil {
				t.Fatal(err)
			}
			malformed[field] = value
			encoded, err := json.Marshal(malformed)
			if err != nil {
				t.Fatal(err)
			}
			if Validate("BrowserAccountObservation", encoded) == nil {
				t.Fatal("unqualified snapshot accepted")
			}
		})
	}
}

func TestChatStartSharedWireFixture(t *testing.T) {
	raw, err := os.ReadFile("../../../tests/fixtures/desktop/chat-start.json")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Input  json.RawMessage
		Output json.RawMessage
	}
	if err = json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if err = Validate("ChatStart", data.Input); err != nil {
		t.Fatal(err)
	}
	if err = Validate("ChatStarted", data.Output); err != nil {
		t.Fatal(err)
	}
	if name := "chat.conversation.start"; !KnownMethod(name) || !RequiresOperationID(name) {
		t.Fatal("missing effect classification", name)
	}
	var input map[string]any
	if err = json.Unmarshal(data.Input, &input); err != nil {
		t.Fatal(err)
	}
	input["approved"] = true
	changed, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if Validate("ChatStart", changed) == nil {
		t.Fatal("unknown approval field accepted")
	}
}

func historyFixture(t *testing.T) ChatHistoryResult {
	t.Helper()
	raw, err := os.ReadFile("../../../tests/fixtures/desktop/chat-history.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate("ChatHistoryResult", raw); err != nil {
		t.Fatal(err)
	}
	var result ChatHistoryResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}
func TestHistoryWireClosedIdentityAndBounds(t *testing.T) {
	r := historyFixture(t)
	if r.Binding.TaskEpoch != "9007199254740993" || r.Binding.TurnGeneration != "18446744073709551615" {
		t.Fatal("lossy original counters")
	}
	for _, m := range []string{"chat.history.list", "chat.history.result"} {
		if !KnownMethod(m) || RequiresOperationID(m) {
			t.Fatal("history classified as effect")
		}
	}
	for _, n := range []int{0, 32, 33} {
		p := ChatHistoryPage{Total: uint32(n), Entries: make([]ChatHistorySummary, n)}
		for i := range p.Entries {
			p.Entries[i] = ChatHistorySummary{Key: r.Key, Binding: r.Binding, ResultId: r.ResultId, ConversationId: r.ConversationId}
		}
		raw, _ := json.Marshal(p)
		if (Validate("ChatHistoryPage", raw) == nil) != (n <= 32) {
			t.Fatal("page bound changed", n)
		}
	}
	for _, text := range []string{strings.Repeat("x", 8191), strings.Repeat("x", 8192), strings.Repeat("x", 8193), strings.Repeat("☀", 2730) + "xx", strings.Repeat("☀", 2731)} {
		r.Text = text
		raw, _ := json.Marshal(r)
		if (Validate("ChatHistoryResult", raw) == nil) != (len(text) <= 8192) {
			t.Fatal("UTF-8 output bound changed", len(text))
		}
	}
	for _, raw := range []string{`{"offset":1025}`, `{"offset":-1}`, `{"offset":0,"ownerId":"other"}`} {
		if Validate("ChatHistoryListRequest", []byte(raw)) == nil {
			t.Fatal("invalid history request")
		}
	}
	r = historyFixture(t)
	raw, _ := json.Marshal(r)
	var v map[string]any
	_ = json.Unmarshal(raw, &v)
	v["handle"] = map[string]any{"handleId": "forged", "binding": r.Binding}
	raw, _ = json.Marshal(v)
	if Validate("ChatHistoryResult", raw) == nil {
		t.Fatal("historical data accepted live handle")
	}
}

// One valid example of every handoff shape, read by both peers.
func handoffFixture(t *testing.T) map[string]map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../../../tests/fixtures/desktop/task-handoff.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string]map[string]any
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func TestTaskHandoffShapesAreClosedAndTyped(t *testing.T) {
	fixture := handoffFixture(t)
	for name, value := range fixture {
		raw, _ := json.Marshal(value)
		if err := Validate(name, raw); err != nil {
			t.Fatal(name, err)
		}
		// No shape takes an address of a Chat parent, of a route or of Codex.
		for _, field := range []string{"parentThreadId", "parentTurnId", "handleId", "threadId", "turnId"} {
			value[field] = "other"
			raw, _ = json.Marshal(value)
			if Validate(name, raw) == nil {
				t.Fatal("unknown field accepted", name, field)
			}
			delete(value, field)
		}
	}
	for _, name := range []string{"catalogue", "list", "status", "result", "operation"} {
		if method := "task.handoff." + name; !KnownMethod(method) || RequiresOperationID(method) {
			t.Fatal("wrong read classification", method)
		}
	}
	for _, name := range []string{"create", "message", "continue", "stop"} {
		if method := "task.handoff." + name; !KnownMethod(method) || !RequiresOperationID(method) {
			t.Fatal("wrong effect classification", method)
		}
	}
	if !KnownMethod("task.owner.list") || RequiresOperationID("task.owner.list") || !KnownMethod("task.owner.stop") || !RequiresOperationID("task.owner.stop") {
		t.Fatal("wrong classification of the owner's methods")
	}
}

func TestAnEmptyCatalogueTakesItsOneReason(t *testing.T) {
	for raw, admitted := range map[string]bool{
		`{"projects":[]}`: true,
		`{"projects":[],"reason":"TASK_CAPABILITY_UNAVAILABLE"}`: true,
		`{"projects":[],"reason":"OTHER"}`:                       false,
	} {
		if (Validate("TaskHandoffCatalogue", []byte(raw)) == nil) != admitted {
			t.Fatal(raw)
		}
	}
}

func TestTaskHandoffShapeLimits(t *testing.T) {
	fixture := handoffFixture(t)
	check := func(name, field string, value any, admitted bool) {
		t.Helper()
		changed := maps.Clone(fixture[name])
		if value == nil {
			delete(changed, field)
		} else {
			changed[field] = value
		}
		raw, _ := json.Marshal(changed)
		if (Validate(name, raw) == nil) != admitted {
			t.Fatalf("%s.%s: admitted is not %v", name, field, admitted)
		}
	}
	for _, name := range []string{"TaskHandoffCreate", "TaskHandoffFollow"} {
		check(name, "message", strings.Repeat("x", 8192), true)
		check(name, "message", strings.Repeat("x", 8193), false)
		check(name, "message", "", false)
	}
	for _, name := range []string{"TaskHandoffCreate", "TaskHandoffFollow", "TaskHandoffStop"} {
		check(name, "deadlineMillis", nil, false)
	}
	check("TaskHandoffFollow", "dispatchId", nil, false)
	check("TaskHandoffStop", "dispatchId", nil, false)
	check("TaskHandoffCreate", "expectedRevision", nil, false)
	check("TaskHandoffCreate", "expectedRevision", strings.Repeat("a", 64), true)
	check("TaskHandoffCreate", "expectedRevision", "HEAD", false)
	check("TaskHandoffProject", "revision", nil, true)
	check("TaskHandoffStatusRequest", "taskId", "t-0123456789abcdef0123456", false)
	check("TaskHandoffStatusRequest", "taskId", "task", false)
	check("TaskHandoffStatusRequest", "includeEvidence", nil, true)
	tooMany := func(value any) []any {
		out := make([]any, 65)
		for i := range out {
			out[i] = value
		}
		return out
	}
	// A status carries what a turn reported only when it was read.
	check("TaskHandoffStatus", "evidence", fixture["TaskHandoffEvidence"], true)
	check("TaskHandoffStatus", "evidence", nil, true)
	check("TaskHandoffReportedCommand", "reportedExitCode", nil, true)
	check("TaskHandoffReportedCommand", "reportedExitCode", 256, false)
	check("TaskHandoffReportedCommand", "reportedExitCode", -1, false)
	check("TaskHandoffGap", "kind", "verified", false)
	check("TaskHandoffEvidence", "reportedPaths", tooMany(fixture["TaskHandoffReportedPath"]), false)
	// The reader names a path of 1024 bytes: deep and CJK names are ordinary.
	longest := strings.Repeat("\u6f22", 341) + "n"
	check("TaskHandoffReportedPath", "path", longest, true)
	check("TaskHandoffReportedPath", "path", longest+"n", false)
	check("TaskHandoffReportedPath", "path", "", false)
	check("TaskHandoffReportedPath", "path", nil, false)
	check("TaskHandoffEvidence", "reportedPaths", []any{map[string]any{"path": longest}}, true)
	// An evidence that was asked for says what became of the read.
	for _, state := range []string{"read", "unreadable", "turn_not_seen_ended"} {
		check("TaskHandoffStatus", "evidenceState", state, true)
	}
	check("TaskHandoffStatus", "evidenceState", "verified", false)
	check("TaskHandoffEvidence", "reportedCommands", tooMany(fixture["TaskHandoffReportedCommand"]), false)
	check("TaskHandoffEvidence", "gaps", nil, false)
	check("TaskHandoffListRequest", "limit", nil, true)
	check("TaskHandoffListRequest", "limit", 0, false)
	check("TaskHandoffListRequest", "limit", 51, false)
	check("TaskHandoffListRequest", "cursor", strings.Repeat("c", 129), false)
	row := fixture["TaskHandoffRow"]
	rows := make([]any, 51)
	for i := range rows {
		rows[i] = row
	}
	check("TaskHandoffList", "rows", rows[:50], true)
	check("TaskHandoffList", "rows", rows, false)
	projects := make([]any, 101)
	for i := range projects {
		projects[i] = fixture["TaskHandoffProject"]
	}
	check("TaskHandoffCatalogue", "projects", projects[:100], true)
	check("TaskHandoffCatalogue", "projects", projects, false)
	check("TaskHandoffRow", "lifecycle", "accepted", false)
	// Whoever answers says whether Codex was asked, or the answer is refused.
	for _, name := range []string{"TaskHandoffStatus", "TaskHandoffResult"} {
		check(name, "observed", nil, false)
	}
	check("TaskHandoffRow", "pending", "deliver", false)
	check("TaskHandoffResult", "text", strings.Repeat("x", 65536), true)
	check("TaskHandoffResult", "text", strings.Repeat("x", 65537), false)
}
