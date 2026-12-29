// The Go owner of a change of the Computer's authority replays what the desktop
// did, as recorded in tests/fixtures/authority-change-cases.json: every
// command must answer the same code, call the connector, the lifecycle, the
// stop journal, the settings and the receipt in the same order, hand the journal
// the same bytes and leave the same settings. Seven rows were since edited. Six
// for a stop left unfinished: three have a new answer, three gained a read of
// the stop journal. One for a drain over a continuity record that cannot be
// read: the desktop said a change was in progress, and none is, so it is
// refused as SETTINGS_UNAVAILABLE. Three rows, answered for a working Agent, are
// not replayed.
package authority_test

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tunneldomain "github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	owner "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	receipts "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/receipt"
	store "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

const fixtures = "../../fixtures/"

var errSynthetic = errors.New("SYNTHETIC_FAILURE")

func id(n string) string { return "00000000-0000-4000-8000-0000000000" + n }

var buildID = strings.Repeat("a", 64)

type plan struct {
	Closed, Running, Starting, Busy, Unresolved, Held, Unconfigured bool

	Document, Custody, Continuity, Binding, Mismatch, Closure, Confirmed, Removal, Apply string

	Unconfirmed []any
	On          [][2]string
	Stale       int
}

type row struct {
	Name, Text string
	Command    json.RawMessage
	Plan       plan
	R          string
	E          []string
	Journal    []map[string]any
	D          string
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, name string) []row {
	t.Helper()
	raw, err := os.ReadFile(fixtures + name)
	must(t, err)
	var table struct{ Cases []row }
	must(t, json.Unmarshal(raw, &table))
	return table.Cases
}

// bench is one desktop over one folder, with the faults of a row.
type bench struct {
	// The receipt calls this case never makes.
	repo.VerificationReceipt
	t       *testing.T
	root    string
	plan    plan
	hooks   [][2]string
	owner   *owner.Service
	service *service.Service
	events  []string
	journal []map[string]any
	save    bool
	lost    bool
	asked   int
	claimed bool
	// stops counts the lifecycle's Stops, proven names the confirmed one.
	stops, proven int
	ids           int
	// generation is the running connector's, "1" where a test names none.
	generation string
}

func (d *bench) file() string { return filepath.Join(d.root, "state", "config.json") }

func (d *bench) digest() string {
	raw, err := os.ReadFile(d.file())
	must(d.t, err)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:16]
}

// note records one call and does what the row does at its first one.
func (d *bench) note(event string) error {
	written := event
	if event == "phase:settings_intent" || event == "phase:settings_ack" {
		written += "@" + d.digest()
	}
	d.events = append(d.events, written)
	var failed error
	for at := 0; at < len(d.hooks); {
		if d.hooks[at][0] != event {
			at++
			continue
		}
		action := d.hooks[at][1]
		d.hooks = slices.Delete(d.hooks, at, at+1)
		switch action {
		case "busy":
			d.plan.Busy = true
		case "starting":
			d.plan.Starting = true
		case "gone":
			d.plan.Running = false
		case "unresolved":
			d.plan.Unresolved = true
		case "save":
			d.save = true
		case "readback":
			d.lost = true
		case "write":
			d.write()
		case "throw":
			failed = errSynthetic
		default:
			d.t.Fatal("unknown action", action)
		}
	}
	return failed
}

// write is another change of the settings owner.
func (d *bench) write() {
	general, err := document.Decode([]byte(`{"openAtLaunch":"home","sidebarDefault":"rail","activityDetail":"technical"}`))
	must(d.t, err)
	object, _ := general.(*document.Object)
	result, err := d.owner.Change(context.Background(), owner.ChangeCommand{Edit: settings.General(object)})
	must(d.t, err)
	if result.Status != owner.Done {
		d.t.Fatal("the other write was not made", result.Code)
	}
}

// documents is the real store with the failures of the stop's write.
type documents struct {
	*store.File
	d *bench
}

func (s documents) SaveConditional(expected, next *document.Object, fence repo.DocumentFence) repo.DocumentWrite {
	if s.d.save {
		s.d.save = false
		return repo.DocumentWrite{Publication: settings.DocumentNotWritten}
	}
	written := s.File.SaveConditional(expected, next, fence)
	if s.d.lost && written.Publication == settings.DocumentCommitted {
		s.d.lost = false
		return repo.DocumentWrite{Publication: settings.DocumentUnknown}
	}
	return written
}

// Closed answers the drain's questions as the rows recorded them. The admission
// asks before a drain begins, which no row knows: there the desktop is open, and
// the service's own tests close it.
func (d *bench) Closed() bool {
	if !slices.Contains(d.events, "continuity") {
		return false
	}
	d.asked++
	d.events = append(d.events, "current")
	return d.plan.Closed || d.plan.Stale > 0 && d.asked >= d.plan.Stale
}

// No recorded command asks a folder or a hold of the desktop.
func (d *bench) Facts() capability.ResumeFacts  { panic("no folder command") }
func (d *bench) QuietForUpdate() (func(), bool) { panic("no update") }

func (d *bench) TransitionStatus(context.Context) (journal.Custody, error) {
	if err := d.note("continuity"); err != nil {
		return journal.Custody{}, err
	}
	if d.plan.Continuity == "throws" {
		return journal.Custody{}, errSynthetic
	}
	return journal.Custody{Restricted: d.plan.Continuity == "pending", Delivery: "not_recorded"}, nil
}

func (d *bench) HasUnconfirmedStop(context.Context) (bool, error) {
	if err := d.note("unconfirmed"); err != nil {
		return false, err
	}
	if len(d.plan.Unconfirmed) == 0 {
		return false, nil
	}
	next := d.plan.Unconfirmed[0]
	d.plan.Unconfirmed = d.plan.Unconfirmed[1:]
	if next == "throws" {
		return false, errSynthetic
	}
	return next == true, nil
}
func (d *bench) BeginStop(context.Context) (connector.StartRevision, error) {
	d.stops++
	return connector.StartRevision{Lifetime: id("a1"), Stop: d.stops}, d.note("lifecycle:begin")
}
func (d *bench) WaitForStop(context.Context) error { return d.note("lifecycle:wait") }
func (d *bench) ConfirmStop(_ context.Context, seen connector.StartRevision) error {
	err := d.note("lifecycle:confirm")
	if err == nil && seen.Stop == d.stops {
		d.proven = d.stops
	}
	return err
}
func (d *bench) ConfirmedStop(_ context.Context, seen connector.StartRevision) (capability.ConfirmedStop, bool) {
	return capability.ConfirmedStop{LifecycleID: id("a1"), StopRevision: "1", PreparationRevision: "0"},
		seen.Stop != 0 && seen.Stop == d.proven && d.plan.Confirmed != "none"
}

func (d *bench) Busy() bool    { return d.plan.Busy || d.claimed }
func (d *bench) Claimed() bool { return d.claimed }
func (d *bench) EndChecks()    {}
func (d *bench) Claim() (func(), bool) {
	if d.Busy() {
		return nil, false
	}
	d.claimed = true
	return func() { d.claimed = false }, true
}

// The connector of a row's desktop: the tunnel owner and the session owner
// under the real owner of the connector's stops.

func (d *bench) Binding() (connectorwire.Binding, bool) {
	return connectorwire.Binding{BuildID: buildID, ProfileID: "profile", BackendGeneration: "backend",
		RuntimeID: "runtime", ConnectorGeneration: cmp.Or(d.generation, "1")}, d.plan.Binding != "none"
}
func (d *bench) close() (connector.Closure, error) {
	if err := d.note("connector:close"); err != nil {
		return connector.Closure{}, err
	}
	if d.plan.Closure == "none" {
		return connector.Closure{}, nil
	}
	recovery := "recovery"
	reply := wire.ComputerConnectorClosed{Recovery: &recovery, Closed: true, Binding: wire.ComputerConnectorBinding{
		BuildId: buildID, ProfileId: "profile", BackendGeneration: "backend", RuntimeId: "runtime", ConnectorGeneration: "1"}}
	if d.plan.Closure == "runtime" {
		reply.Binding.RuntimeId = "other"
	}
	if d.plan.Closure == "backend" {
		reply.Binding.BackendGeneration = "other"
	}
	raw, err := json.Marshal(reply)
	must(d.t, err)
	sum := sha256.Sum256(raw)
	// "open" is a close that answered that it did not close.
	return connector.Closure{Closed: d.plan.Closure != "open", OperationID: id("c1"), Digest: hex.EncodeToString(sum[:]),
		Binding: connectorwire.Binding{BackendGeneration: reply.Binding.BackendGeneration, RuntimeID: reply.Binding.RuntimeId}}, nil
}

type tunnel struct {
	capability.StartTunnel
	d *bench
}

func (c tunnel) State() tunneldomain.State {
	return tunneldomain.State{Running: c.d.plan.Running, Unresolved: c.d.plan.Unresolved}
}
func (c tunnel) Closing(bool) {}
func (c tunnel) Stop() error  { return c.d.note("connector:stop") }

type session struct {
	capability.StartSession
	d *bench
}

func (s session) Binding() (connectorwire.Binding, bool)       { return s.d.Binding() }
func (session) LimitReached(context.Context) (time.Time, bool) { return time.Time{}, false }
func (s session) Last() connector.Session {
	binding, open := s.Binding()
	return connector.Session{Binding: binding, Open: open}
}
func (s session) Close(context.Context, capability.CloseOrder) (connector.Closure, error) {
	return s.d.close()
}

// onDesktop is what the owner of the stops asks the desktop.
type onDesktop struct{ capability.StartDesktop }

func (onDesktop) Fresh() bool { return false }

// starts is the real owner of the connector's stops. A start under way and an
// effect of unknown outcome are the row's.
type starts struct {
	*start.Service
	d *bench
}

func (s starts) State(context.Context, start.StateQuery) (*start.StateResult, error) {
	return &start.StateResult{Starting: s.d.plan.Starting, Unresolved: s.d.plan.Unresolved}, nil
}

// over composes the connector of a change over the owner of its stops.
func over(d *bench, lifecycle capability.StartLifecycle, stopped capability.StartTunnel, sessions capability.StartSession) start.Connector {
	owner := start.New(start.Dependencies{Records: nothingShown{}, Stops: unrecorded{d}, Slot: d, Reservation: reserved{d},
		Lifecycle: lifecycle, Tunnel: stopped, Session: sessions, Desktop: onDesktop{}, Log: unlogged{}})
	return start.Connector{Tunnel: stopped, Slot: d, Session: sessions, Starts: starts{owner, d}, Ended: func(bool) {}}
}

// unrecorded is the journal as the owner of the stops looks at it, apart from
// the steps the change is recorded to take.
type unrecorded struct{ *bench }

func (u unrecorded) Status(context.Context) (journal.StopLedger, error) {
	return journal.StopLedger{}, nil
}
func (unrecorded) ForgetReleasedStop(context.Context) error { return nil }

// reserved is the start owner's view of the reservation the change holds.
type reserved struct{ d *bench }

func (r reserved) HoldStart(ctx context.Context) (func(), bool) {
	return service.Reservation{Authority: r.d.service}.HoldStart(ctx)
}
func (r reserved) Held(ctx context.Context) bool {
	return service.Reservation{Authority: r.d.service}.Held(ctx)
}
func (r reserved) Stands(ctx context.Context) bool {
	return service.Reservation{Authority: r.d.service}.Stands(ctx)
}

// Revision and Prepare complete the lifecycle as a start sees it.
func (d *bench) Revision(context.Context) (connector.StartRevision, error) {
	return connector.StartRevision{Lifetime: id("a1"), Stop: d.stops}, nil
}
func (d *bench) Prepare(context.Context, string, connector.StartRevision) error { return errSynthetic }

func (d *bench) Status(context.Context) (journal.StopLedger, error) {
	if err := d.note("status"); err != nil {
		return journal.StopLedger{}, err
	}
	switch d.plan.Custody {
	case "throws":
		return journal.StopLedger{}, errSynthetic
	case "pending":
		return journal.StopLedger{Entries: []journal.StopEntry{{Phase: journal.StopEffectIntent}}}, nil
	}
	return journal.StopLedger{}, nil
}

// handed keeps what the journal was given, without the members that it fills.
func (d *bench) handed(value any) {
	raw, err := json.Marshal(value)
	must(d.t, err)
	var members map[string]any
	must(d.t, json.Unmarshal(raw, &members))
	for name, member := range members {
		if member == "" {
			delete(members, name)
		}
	}
	d.journal = append(d.journal, members)
}

func (d *bench) Begin(_ context.Context, request journal.StopRequest) (journal.StopEntry, bool, error) {
	d.handed(request)
	if err := d.note("admit"); err != nil {
		return journal.StopEntry{}, false, err
	}
	request.RuntimeID, request.BackendGeneration, request.BuildID = "runtime", "backend", buildID
	switch d.plan.Mismatch {
	case "runtime":
		request.RuntimeID = "other"
	case "backend":
		request.BackendGeneration = "other"
	case "build":
		request.BuildID = strings.Repeat("b", 64)
	}
	return journal.StopEntry{Request: request, Phase: journal.StopEffectIntent}, true, nil
}

func (d *bench) Advance(
	_ context.Context, parentID string, phase journal.StopPhase, closure *journal.StopClosure,
	intent *journal.StopSettingsPlan, saved *journal.StopSettingsReceipt, cleanup *journal.StopCleanupReceipt,
) (journal.StopEntry, error) {
	d.handed(struct {
		Parent  string                       `json:"parentOperationId"`
		Phase   journal.StopPhase            `json:"phase"`
		Closure *journal.StopClosure         `json:"closure,omitempty"`
		Intent  *journal.StopSettingsPlan    `json:"settingsIntent,omitempty"`
		Saved   *journal.StopSettingsReceipt `json:"settingsAck,omitempty"`
		Cleanup *journal.StopCleanupReceipt  `json:"cleanupAck,omitempty"`
	}{parentID, phase, closure, intent, saved, cleanup})
	return journal.StopEntry{Phase: phase}, d.note("phase:" + string(phase))
}

func (d *bench) Clear(context.Context) error { return d.note("receipt:clear") }

func (d *bench) Remove(_ context.Context, parentID, effectID string) (journal.Removal, error) {
	if err := d.note("receipt:remove"); err != nil {
		return journal.Removal{}, err
	}
	if d.plan.Removal == "other" {
		parentID = id("ff")
	}
	return journal.Removal{ParentOperationID: parentID, EffectID: effectID, RootDevice: "1", RootInode: "2"}, nil
}

func open(t *testing.T, given plan, text string) *bench {
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	d := &bench{t: t, root: root, plan: given, hooks: slices.Clone(given.On)}
	must(t, os.Mkdir(filepath.Join(root, "state"), 0o700))
	must(t, os.WriteFile(d.file(), []byte(text), 0o600))
	file, err := store.Open(filepath.Join(root, "state"))
	must(t, err)
	d.owner = owner.New(owner.Dependencies{Documents: documents{file, d}, NewID: func() string { return id("aa") }})
	_, err = d.owner.Initialize(context.Background(), owner.InitializeCommand{})
	must(t, err)
	at, err := time.Parse(time.RFC3339, "2026-10-04T09:00:00.000Z")
	must(t, err)
	deps := service.Dependencies{
		Records: owner.Authorities{Settings: d.owner}, Stops: d, Continuity: d, Lifecycle: d,
		Connector: over(d, d, tunnel{d: d}, session{d: d}),
		Receipts:  d, Desktop: d, Now: func() time.Time { return at },
		NewID: func() string { d.ids++; return id(fmt.Sprintf("%02d", d.ids)) },
	}
	if given.Unconfigured {
		deps.Records = nil
	}
	d.service = service.New(deps)
	return d
}

// worked reports a row whose answer a working Agent gave. No desktop has one.
func worked(c row) bool {
	return c.R == "CODEX_HOST_TASK_IN_PROGRESS" ||
		slices.ContainsFunc(c.Plan.On, func(hook [2]string) bool { return hook[1] == "agent" })
}

func TestAuthorityChangeRows(t *testing.T) {
	texts, replayed := map[string]string{}, 0
	for _, c := range load(t, "authority-change-cases.json") {
		if name, ok := strings.CutPrefix(c.Name, "document:"); ok {
			texts[name] = c.Text
			continue
		}
		if worked(c) {
			continue
		}
		replayed++
		t.Run(c.Name, func(t *testing.T) { replay(t, c, texts) })
	}
	if replayed < 97 {
		t.Fatal("rows are missing", replayed)
	}
}

// expected is the status the desktop's answer stands for, which it has no word
// for: a lost write or an unconfirmed stop is unknown, and a drain that stops
// being current is unknown once the journal was handed its stop.
func expected(c row) service.Status {
	switch c.R {
	case "ok":
		return service.Done
	case "throws", "CONNECTOR_STOP_UNCONFIRMED", "SETTINGS_WRITE_FAILED":
		return service.Unknown
	case "AUTHORITY_CHANGE_IN_PROGRESS":
		if len(c.Journal) != 0 {
			return service.Unknown
		}
	}
	return service.Refused
}

func replay(t *testing.T, c row, texts map[string]string) {
	name := c.Plan.Document
	if name == "" {
		name = "ready"
	}
	d := open(t, c.Plan, texts[name])
	before := d.digest()
	ctx := context.Background()
	if c.Plan.Held {
		held, err := d.service.Hold(ctx, service.HoldCommand{Holder: service.ConnectorStart})
		must(t, err)
		defer held.Release()
	}
	value, err := document.Decode(c.Command)
	must(t, err)
	command, _ := value.(*document.Object)
	keyed := command.Text("kind") == "connector.configure"
	result, err := d.service.Change(ctx, service.ChangeCommand{Command: command,
		Apply: func(ctx context.Context) (connector.Recorded, error) {
			// The key change's owner asks for the authority itself.
			if keyed {
				release, refused := service.Reservation{Authority: d.service}.ReserveKeyChange(ctx)
				if release == nil {
					return refused, nil
				}
				defer release()
			}
			must(t, d.note("apply"))
			switch d.plan.Apply {
			case "throws":
				return connector.Recorded{}, errSynthetic
			case "refused":
				return connector.Recorded{Status: connector.RecordRefused, Code: "WORKSPACE_NOT_FOUND"}, nil
			}
			return connector.Recorded{Status: connector.RecordDone}, nil
		}})
	must(t, err)
	answer, wanted := result.Code, c.R
	if result.Status == service.Done {
		answer = "ok"
	}
	// A change that fails outside a drain reaches the desktop's caller as an
	// exception; here it is an answer of unknown outcome.
	if wanted == "throws" {
		wanted = "SETTINGS_WRITE_FAILED"
	}
	if answer != wanted {
		t.Errorf("answered %s, the desktop %s", answer, wanted)
	}
	if status := expected(c); result.Status != status {
		t.Errorf("status %d, the row's answer means %d", result.Status, status)
	}
	events := d.events
	if events == nil {
		events = []string{}
	}
	if !slices.Equal(events, c.E) {
		t.Errorf("called %v\nthe desktop %v", events, c.E)
	}
	if len(d.journal) != len(c.Journal) || len(c.Journal) > 0 && !reflect.DeepEqual(d.journal, c.Journal) {
		t.Errorf("handed the journal %v\nthe desktop %v", d.journal, c.Journal)
	}
	if got := d.digest(); got != c.D {
		written, _ := os.ReadFile(d.file())
		t.Errorf("left other settings:\n%s", written)
	}
	if result.Applied != (keyed || slices.Contains(c.E, "apply")) {
		t.Error("applied", result.Applied)
	}
	// The desktop advances the journal to stop_ack once its connector is
	// confirmed stopped, and to settings_ack once the stopped settings are
	// written: the answer says both, whatever became of the change. A change
	// which only takes access away journals neither, and says its halt.
	reached := func(phase string) bool {
		return slices.ContainsFunc(c.E, func(event string) bool { return strings.HasPrefix(event, phase) })
	}
	halted := !slices.Contains(c.E, "admit") && slices.Contains(c.E, "connector:stop") && reached("lifecycle:confirm")
	if result.ConnectorStopped != (halted || reached("phase:stop_ack")) || result.SettingsStopped != reached("phase:settings_ack") {
		t.Error("says stopped", result.ConnectorStopped, result.SettingsStopped)
	}
	// Refused says that nothing of the change was written or admitted.
	if result.Status == service.Refused && (keyed || !result.Applied) && (len(d.journal) != 0 || d.digest() != before) {
		t.Error("refused although it wrote")
	}
	// No reservation and no slot outlives a change.
	if d.claimed {
		t.Error("the connector's slot is kept")
	}
	again, err := d.service.Hold(ctx, service.HoldCommand{Holder: service.AuthorityChange})
	must(t, err)
	if (again.Release == nil) != c.Plan.Held {
		t.Error("the reservation is kept", again.HeldBy)
	}
}

// The journal and the desktop digest the same text alike, and derive one
// approval from one document.
func TestAuthorityDigestRows(t *testing.T) {
	raw, err := os.ReadFile(fixtures + "authority-change-digests.json")
	must(t, err)
	var table struct {
		Cases []struct {
			Name                                string
			Command                             json.RawMessage
			CommandDigest, RequestDigest        string
			Text, SettingsDigest, ConsentDigest string
			Approval                            map[string]any
			Raw                                 []byte
			PriorReceiptDigest                  *string
			RemovalDigest                       string
		}
	}
	must(t, json.Unmarshal(raw, &table))
	seen := map[string]int{}
	for _, c := range table.Cases {
		kind, _, _ := strings.Cut(c.Name, ":")
		seen[kind]++
		t.Run(c.Name, func(t *testing.T) {
			switch kind {
			case "command":
				value, err := document.Decode(c.Command)
				must(t, err)
				command, _ := value.(*document.Object)
				if got := journal.CommandDigest(command); got != c.CommandDigest {
					t.Error("command digest", got)
				}
				if got := journal.RequestDigest(command, 12, 3, 2); got != c.RequestDigest {
					t.Error("request digest", got)
				}
			case "settings":
				value, err := document.Decode([]byte(c.Text))
				must(t, err)
				object, _ := value.(*document.Object)
				d, err := document.Parse(object)
				must(t, err)
				if got := settings.DocumentDigest(d); got != c.SettingsDigest {
					t.Error("settings digest", got)
				}
				if got := settings.ConsentDigest(d); got != c.ConsentDigest {
					t.Error("consent digest", got)
				}
				approval, err := settings.Approval(d)
				must(t, err)
				if got := spelled(t, approval); !reflect.DeepEqual(got, stated(c.Approval)) {
					t.Errorf("approval %v\nthe desktop %v", got, stated(c.Approval))
				}
			case "receipt":
				root, err := filepath.EvalSymlinks(t.TempDir())
				must(t, err)
				must(t, os.Chmod(root, 0o700))
				file := filepath.Join(root, "connector-verification-receipt.json")
				if len(c.Raw) != 0 {
					must(t, os.WriteFile(file, c.Raw, 0o600))
				}
				target, err := receipts.Open(root)
				must(t, err)
				removal, err := target.Remove(context.Background(), id("01"), id("04"))
				must(t, err)
				prior := ""
				if c.PriorReceiptDigest != nil {
					prior = *c.PriorReceiptDigest
				}
				if removal.Prior != prior {
					t.Error("prior digest", removal.Prior)
				}
				removal.RootDevice, removal.RootInode = "1", "2"
				if got := removal.Digest(); got != c.RemovalDigest {
					t.Error("removal digest", got)
				}
				if _, err := os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
					t.Error("the receipt is left", err)
				}
			default:
				t.Fatal("unknown row")
			}
		})
	}
	if seen["command"] == 0 || seen["settings"] == 0 || seen["receipt"] != 4 {
		t.Fatal("rows are missing", seen)
	}
}

// stated drops a Git history choice that was never made: the Go approval does
// not keep whether an ungranted one was stated.
func stated(approval map[string]any) map[string]any {
	folders, _ := approval["workspaces"].([]any)
	for _, folder := range folders {
		if members, ok := folder.(map[string]any); ok && members["gitHistoryApproved"] == false {
			delete(members, "gitHistoryApproved")
		}
	}
	return approval
}

// spelled is the Go approval under the desktop's member names.
func spelled(t *testing.T, approval any) map[string]any {
	raw, err := json.Marshal(approval)
	must(t, err)
	var members any
	must(t, json.Unmarshal(raw, &members))
	var lower func(any) any
	lower = func(value any) any {
		switch v := value.(type) {
		case []any:
			out := make([]any, len(v))
			for i := range v {
				out[i] = lower(v[i])
			}
			return out
		case map[string]any:
			out := map[string]any{}
			for name, member := range v {
				switch name {
				case "ExpiresAt":
					continue
				case "OwnerID":
					name = "ownerId"
				case "ComputerID":
					name = "computerId"
				case "WorkspaceID":
					name = "workspaceId"
				default:
					name = strings.ToLower(name[:1]) + name[1:]
				}
				// A member the desktop leaves out is empty here.
				if member == nil && (name == "gitMetadata" || name == "workspaces" || name == "excludedPaths" || name == "capabilities") {
					if name != "gitMetadata" {
						out[name] = []any{}
					}
					continue
				}
				if member == "" && name == "filePolicy" || member == false && name == "gitHistoryApproved" {
					continue
				}
				out[name] = lower(member)
			}
			delete(out, "restrictionSource")
			return out
		}
		return value
	}
	out, _ := lower(members).(map[string]any)
	return out
}

// overlapped is the launch root's owner; begun runs once a change's Stop of the
// lifecycle has answered, and only the first time.
type overlapped struct {
	lifecycle.Launch
	begun func()
}

func (o *overlapped) BeginStop(ctx context.Context) (connector.StartRevision, error) {
	revision, err := o.Launch.BeginStop(ctx)
	if begun := o.begun; begun != nil {
		o.begun = nil
		begun()
	}
	return revision, err
}

// An owner's Stop asked while a change stops an idle connector waits for it:
// neither takes the other's confirmation away.
func TestAnOwnerStopOverlappingAStoppedChange(t *testing.T) {
	var text string
	for _, c := range load(t, "authority-change-cases.json") {
		if c.Name == "document:ready" {
			text = c.Text
		}
	}
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		d := open(t, plan{}, text)
		lifetime := &overlapped{Launch: launchRoot(t, d.root)}
		idle := over(d, lifetime, tunnel{d: d}, session{d: d})
		stops := idle.Starts.(starts).Service
		changes := service.New(service.Dependencies{Records: owner.Authorities{Settings: d.owner}, Stops: d,
			Continuity: d, Lifecycle: lifetime, Connector: idle, Receipts: d, Desktop: d,
			Now: clock{}.Now, NewID: func() string { return id("01") }})
		d.service = changes
		var stopped *start.StopResult
		done := make(chan struct{})
		lifetime.begun = func() {
			go func() {
				defer close(done)
				stopped, _ = stops.Stop(ctx, start.StopCommand{Owner: true})
			}()
			synctest.Wait()
		}
		command, err := document.Decode([]byte(`{"kind":"host.verify-codex"}`))
		must(t, err)
		object, _ := command.(*document.Object)
		result, err := changes.Change(ctx, service.ChangeCommand{Command: object,
			Apply: func(context.Context) (connector.Recorded, error) {
				return connector.Recorded{Status: connector.RecordDone}, nil
			}})
		must(t, err)
		<-done
		if result.Status != service.Done || stopped.Status != start.Done {
			t.Fatal(result.Status, result.Code, stopped.Status, stopped.Code)
		}
	})
}
