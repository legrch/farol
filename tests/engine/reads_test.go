//go:build darwin || linux

// The reads of one connector session run beside each other.
package engine

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// leaseAnswer is how long the adapter's stream waits for a call that is
// answered under its execution lease (apps/desktop/bridge/lane.ts). A call it
// gives up ends the stream, and with it every tool of the session.
const leaseAnswer = 18 * time.Second

// expired checks the answer of a search that ran to its deadline: what it has
// proven, which in the slow file is nothing, and that it did not read all.
func expired(t *testing.T, outcome wire.Outcome) {
	t.Helper()
	got := data[wire.ComputerSearchResponse](t, "ComputerSearchResponse", outcome)
	if outcome.Status != "ok" || !got.ScanLimited || got.ResultLimited || string(got.Matches) != "[]" {
		t.Fatalf("a search at its deadline: %s %s %s", outcome.Status, value(outcome.Code), outcome.Data)
	}
}

// slowText is what a search for slowPattern does not get through in its time: at
// each character of a line the pattern may begin and run to the line's end. A
// search ends between two lines, so one line must stay short work on a busy Mac
// too, where eight searches share three processors. A whole scan must take well
// over the five seconds on the fastest machine as well, so the file is nearly the
// largest that a search reads, eight megabytes.
func slowText() string { return strings.Repeat(strings.Repeat("a", 300)+"\n", 27000) }

const slowPattern = "a.{0,1000}z"

// Four searches that each run to the five seconds a search may take are twenty
// seconds one after another, and a read sent behind them would wait for all of
// them.
func TestSlowSearchesOfOneSessionDoNotHoldBackItsOtherCalls(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	fx.write(t, "workspace/slow.txt", slowText())
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	c := e.connect()
	c.discover()

	began := time.Now()
	var searches []string
	for range 4 {
		searches = append(searches, c.start("computer.workspace.search",
			c.target(map[string]any{"workspaceId": fx.folder, "relativePath": "slow.txt", "pattern": slowPattern}), ""))
	}
	read := c.start("computer.workspace.read", c.target(map[string]any{"workspaceId": fx.folder, "relativePath": "status.txt"}), "")
	if got := data[wire.ComputerReadResponse](t, "ComputerReadResponse", c.outcome(read)); got.Text != before {
		t.Fatalf("read: %q", got.Text)
	}
	if took := time.Since(began); took > 4*time.Second {
		t.Errorf("a read behind four searches was answered after %s", took)
	}
	for _, id := range searches {
		expired(t, c.outcome(id))
	}
	if took := time.Since(began); took > leaseAnswer {
		t.Errorf("the last of four searches was answered after %s, past the %s the adapter waits", took, leaseAnswer)
	}
}

// A search holds a file in memory while it runs, so the searches of every
// session share eight places. One that finds none waits for its turn: it is
// not refused, and a read, which takes no place, does not wait with it.
func TestSearchesOfAllSessionsShareTheEnginesPlaces(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	fx.write(t, "workspace/slow.txt", slowText())
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	c := e.connect()
	c.discover()
	other := e.joins()
	other.calls = 1000
	other.discover()

	search := func(from *connector) string {
		return from.start("computer.workspace.search",
			from.target(map[string]any{"workspaceId": fx.folder, "relativePath": "slow.txt", "pattern": slowPattern}), "")
	}
	first := time.Now()
	var held []string
	for range 8 {
		held = append(held, search(c))
	}
	// Time for the eight to take their places. On a busy machine one of them may
	// come after the ninth, and then waits in its stead.
	time.Sleep(time.Second)
	began := time.Now()
	ninth := search(other)
	read := other.start("computer.workspace.read", other.target(map[string]any{"workspaceId": fx.folder, "relativePath": "status.txt"}), "")
	if got := data[wire.ComputerReadResponse](t, "ComputerReadResponse", other.outcome(read)); got.Text != before {
		t.Fatalf("read: %q", got.Text)
	}
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("a read beside a waiting search was answered after %s", took)
	}
	expired(t, other.outcome(ninth))
	for _, id := range held {
		expired(t, c.outcome(id))
	}
	// Each runs its five seconds, so no place is free before the fifth second and
	// the one that waited for it ends in the tenth. Beside each other all nine
	// would have ended in the sixth.
	if took := time.Since(first); took < 9*time.Second {
		t.Errorf("nine searches ran beside each other: all were answered after %s", took)
	}
}

// A search that waits for a place has read nothing, so the owner's Stop comes
// before it. The Stop waits five seconds for the members to leave, which the
// eight searches under way do; a ninth that ran after them would hold its
// member past that, and the Stop would stay unconfirmed.
func TestAStopComesBeforeASearchThatWaitsForAPlace(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/slow.txt", slowText())
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	c := e.connect()
	c.discover()
	other := e.joins()
	other.calls = 1000
	other.discover()

	search := func(from *connector) string {
		return from.start("computer.workspace.search",
			from.target(map[string]any{"workspaceId": fx.folder, "relativePath": "slow.txt", "pattern": slowPattern}), "")
	}
	var held []string
	for range 8 {
		held = append(held, search(c))
	}
	time.Sleep(time.Second)
	ninth := search(other)
	time.Sleep(1500 * time.Millisecond)

	began := time.Now()
	stop := e.start("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop")
	if got := other.outcome(ninth); got.Status != "refused" || value(got.Code) != "COMPUTER_MCP_STOPPING" {
		t.Errorf("the waiting search: %s %s", got.Status, value(got.Code))
	}
	// The refusal says that it never ran. The Stop itself waits five seconds.
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the waiting search was answered %s after the Stop", took)
	}
	// The searches under way end at the Stop too, so both processes can leave.
	for _, id := range held {
		if got := c.outcome(id); got.Status != "refused" || value(got.Code) != "COMPUTER_MCP_STOPPING" {
			t.Errorf("a search under way: %s %s", got.Status, value(got.Code))
		}
	}
	other.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
	// The Stop closes the wire once the last one has left, which can be before
	// that leave is answered; a Stop that is done says it left.
	c.start("computer.member.leave", wire.ComputerMemberLeave{}, "")
	if stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped", e.outcome(stop)); stopped.Status != "done" {
		t.Errorf("the Stop: %s %s", stopped.Status, value(stopped.Code))
	}
}

// An update takes the fence alone and waits for nobody. A search reads only, so
// it does not hold the update off: neither one under way nor one that waits.
func TestAnUpdateDrainsPastSearches(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/slow.txt", slowText())
	fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	c := e.connect()
	c.discover()
	other := e.joins()
	other.calls = 1000
	other.discover()

	search := func(from *connector) string {
		return from.start("computer.workspace.search",
			from.target(map[string]any{"workspaceId": fx.folder, "relativePath": "slow.txt", "pattern": slowPattern}), "")
	}
	var held []string
	for range 8 {
		held = append(held, search(c))
	}
	time.Sleep(time.Second)
	ninth := search(other)
	time.Sleep(time.Second)

	e.ok("computer.launch.drain", wire.Empty{}, "drain")
	for _, id := range held {
		if got := c.outcome(id); got.Status != "refused" || value(got.Code) != "COMPUTER_UPDATE_DRAIN_ACTIVE" {
			t.Errorf("a search under way: %s %s", got.Status, value(got.Code))
		}
	}
	if got := other.outcome(ninth); got.Status != "refused" || value(got.Code) != "COMPUTER_UPDATE_DRAIN_ACTIVE" {
		t.Errorf("the waiting search: %s %s", got.Status, value(got.Code))
	}
	// One asked while the update holds the fence is told of the update too.
	late := search(other)
	if got := other.outcome(late); got.Status != "refused" || value(got.Code) != "COMPUTER_UPDATE_DRAIN_ACTIVE" {
		t.Errorf("a search during the drain: %s %s", got.Status, value(got.Code))
	}
	e.ok("computer.launch.release", wire.Empty{}, "release")
	// The connector goes on once the update lets the fence go.
	if got := c.read("status.txt"); got.Text != before {
		t.Errorf("read after the drain: %q", got.Text)
	}
}

// The composed drain reads the mutations an earlier release left in the launch
// root itself: a record that may have run, or a name nobody knows, holds the
// update off. A refusal keeps no fence, so the next drain is judged anew.
func TestAnUpdateWaitsForAnEarlierMutation(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	records := filepath.Join(fx.state, "secure-mcp-connector", "computer-authority", "mutations")
	must(t, os.MkdirAll(records, 0700))
	prepared := `{"schemaVersion":1,"kind":"workspace_mutation","record":{"identity":{"operationId":"op","ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":7,"participantId":"participant"},"workspaceId":"work","requestDigest":"` +
		strings.Repeat("a", 64) + `","phase":"prepared","outcome":null}}` + "\n"
	refused := strings.Replace(prepared, `"phase":"prepared","outcome":null`,
		`"phase":"failed","outcome":{"code":"WORKSPACE_NOT_FOUND","source":"native-workspace"}`, 1)
	record := filepath.Join(records, digest(`["op","owner","session","task",7,"participant"]`)+".json")
	foreign := filepath.Join(records, "notes.txt")

	waits := func(operation string) {
		t.Helper()
		got := e.call("computer.launch.drain", wire.Empty{}, operation)
		if got.Status != "refused" || value(got.Code) != "UPDATE_WORK_PENDING" {
			t.Fatalf("%s: %s %s", operation, got.Status, value(got.Code))
		}
	}
	passes := func(operation string) {
		t.Helper()
		e.ok("computer.launch.drain", wire.Empty{}, operation)
		e.ok("computer.launch.release", wire.Empty{}, operation+"-release")
	}
	must(t, os.WriteFile(record, []byte(prepared), 0600))
	waits("drain-prepared")
	must(t, os.WriteFile(record, []byte(refused), 0600))
	passes("drain-settled")
	must(t, os.WriteFile(foreign, nil, 0600))
	waits("drain-foreign")
	must(t, os.Remove(foreign))
	passes("drain-after")
	must(t, os.Remove(record))
	passes("drain-empty")
}

// The read goes through the typed contract, and its caller sees the wire it
// always had: the whole file, a part of it, a refusal with what refused it, and
// a body that is not the wire's told so without its contents.
func TestAReadOverTheWireKeepsItsAnswers(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	const text = "<a> & 🌊\n"
	target := fx.write(t, "workspace/status.txt", text)
	must(t, os.Symlink(target, filepath.Join(fx.workspace, "link.txt")))
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	c := e.connect()
	c.discover()
	if !slices.Contains(c.identity.Capabilities, "computer.workspace.read") {
		t.Fatalf("the connector offers %q", c.identity.Capabilities)
	}
	ask := func(extra map[string]any) map[string]any {
		body := map[string]any{"workspaceId": fx.folder, "relativePath": "status.txt"}
		maps.Copy(body, extra)
		return c.target(body)
	}

	whole := c.read("status.txt")
	if whole.Text != text || whole.Bytes != strconv.Itoa(len(text)) || whole.Sha256 != digest(text) || whole.Page != nil {
		t.Errorf("the whole file: %+v", whole)
	}
	part := data[wire.ComputerReadResponse](t, "ComputerReadResponse", c.ok("computer.workspace.read", ask(map[string]any{"range": map[string]any{"offset": "0", "length": 4}}), ""))
	if part.Text != "<a> " || part.Bytes != "4" || part.Page == nil || part.Page.Offset != "0" || part.Page.Size != strconv.Itoa(len(text)) || value(part.Page.NextOffset) != "4" {
		t.Errorf("a part: %+v", part)
	}

	body := ask(map[string]any{"relativePath": "link.txt"})
	outcome := c.call("computer.workspace.read", body, "")
	refusal := data[wire.ComputerReadRefusal](t, "ComputerReadRefusal", outcome)
	if outcome.Status != "refused" || value(outcome.Code) != "WORKSPACE_PATH_REFUSED" || refusal.Code != "WORKSPACE_PATH_REFUSED" || refusal.Source != "native-workspace" ||
		value(refusal.Stage) != "target" || value(refusal.Reason) != "link_not_supported" || len(value(refusal.DiagnosticBinding)) != 64 ||
		refusal.Request == nil || refusal.Request.CallId != body["callId"] || refusal.Request.RelativePath != "link.txt" {
		t.Errorf("a link: %s %s %s", outcome.Status, value(outcome.Code), outcome.Data)
	}

	for name, body := range map[string]map[string]any{
		"unknown field":       ask(map[string]any{"root": fx.workspace}),
		"null":                ask(map[string]any{"range": nil}),
		"name in snake case":  ask(map[string]any{"owner_id": "owner"}),
		"number for a string": ask(map[string]any{"generation": 1}),
	} {
		outcome := c.call("computer.workspace.read", body, "")
		if outcome.Status != "refused" || value(outcome.Code) != "invalid_read_request" || string(outcome.Data) != `{"code":"invalid_read_request","source":"transport","retry":"never"}` {
			t.Errorf("%s: %s %s %s", name, outcome.Status, value(outcome.Code), outcome.Data)
		}
	}

	// A caller of an earlier engine is refused by the wire before any method.
	current := *c.context
	c.context = &wire.Context{ProfileId: current.ProfileId, BackendGeneration: "an-earlier-engine"}
	if got := c.refused("computer.workspace.read", ask(nil), ""); got != "stale backend context" {
		t.Errorf("an old generation: %q", got)
	}
	c.context = &current
	if got := c.read("status.txt"); got.Text != text {
		t.Errorf("after the refusals: %q", got.Text)
	}
}
