// The Go owner of a change of the Computer's authority replays what the desktop
// did, as recorded in tests/fixtures/authority-change-cases.json: every
// command must answer the same code, call the connector, the lifecycle, the
// stop journal and the settings in the same order, hand the journal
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

	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	startcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/start"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

const fixtures = "../../fixtures/"

var errSynthetic = errors.New("SYNTHETIC_FAILURE")

func id(n string) string { return "00000000-0000-4000-8000-0000000000" + n }

var buildID = strings.Repeat("a", 64)

type plan struct {
	Closed     bool
	Running    bool
	Starting   bool
	Busy       bool
	Unresolved bool
	Held       bool

	Document   string
	Custody    string
	Continuity string
	Binding    string
	Mismatch   string
	Closure    string
	Confirmed  string
	Removal    string
	Apply      string

	Unconfirmed []any
	On          [][2]string
	Stale       int
}

type row struct {
	Name    string
	Text    string
	Command json.RawMessage
	Plan    plan
	R       string
	E       []string
	Journal []map[string]any
	D       string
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
	var table struct {
		Cases []row
	}
	must(t, json.Unmarshal(raw, &table))
	return table.Cases
}

// bench is one desktop over one folder, with the faults of a row.
type bench struct {
	t       *testing.T
	root    string
	plan    plan
	hooks   [][2]string
	holder  *settingscap.Capability
	service *authoritycap.Capability
	// reservation is the one holder of a change.
	reservation *reservationcap.Capability
	events      []string
	journal     []map[string]any
	save        bool
	lost        bool
	asked       int
	claimed     bool
	// stops counts the lifecycle's Stops, proven names the confirmed one.
	stops  int
	proven int
	ids    int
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
	result := d.holder.Change(context.Background(), request.Change{Edit: settings.General(object)})
	must(d.t, err)
	if result.Status != settingscap.Done {
		d.t.Fatal("the other write was not made", result.Code)
	}
}

// documents is the real store with the failures of the stop's write.
type documents struct {
	*settingsrepo.Repo
	d *bench
}

func (s documents) ReplaceDocument(p repoport.ReplaceDocumentParams) repoport.DocumentWrite {
	if s.d.save {
		s.d.save = false
		return repoport.DocumentWrite{Written: document.NotWritten}
	}
	written := s.Repo.ReplaceDocument(p)
	if s.d.lost && written.Written == document.Committed {
		s.d.lost = false
		return repoport.DocumentWrite{Written: document.Unknown}
	}
	return written
}

// Closed answers the drain's questions as the rows recorded them. The admission
// asks before a drain begins, which no row knows: there the desktop is open, and
// the service's own tests close it.
func (d *bench) Facts() host.Facts {
	return host.Facts{Closed: d.closed()}
}

func (d *bench) closed() bool {
	if !slices.Contains(d.events, "continuity") {
		return false
	}
	d.asked++
	d.events = append(d.events, "current")
	return d.plan.Closed || d.plan.Stale > 0 && d.asked >= d.plan.Stale
}

// No recorded command asks a hold of the desktop.
func (d *bench) QuietForUpdate() (func(), bool) { panic("no update") }

func (d *bench) TransitionStatus(context.Context) (journal.Custody, error) {
	if err := d.note("continuity"); err != nil {
		return journal.Custody{}, err
	}
	if d.plan.Continuity == "throws" {
		return journal.Custody{}, errSynthetic
	}
	return journal.Custody{
		Restricted: d.plan.Continuity == "pending",
		Delivery:   "not_recorded",
	}, nil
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
	return connector.StartRevision{
		Lifetime: id("a1"),
		Stop:     d.stops,
	}, d.note("lifecycle:begin")
}
func (d *bench) WaitForStop(context.Context) error { return d.note("lifecycle:wait") }
func (d *bench) ConfirmStop(_ context.Context, seen connector.StartRevision) error {
	err := d.note("lifecycle:confirm")
	if err == nil && seen.Stop == d.stops {
		d.proven = d.stops
	}
	return err
}
func (d *bench) ConfirmedStop(_ context.Context, seen connector.StartRevision) *capabilityport.ConfirmedStop {
	if !(seen.Stop != 0 && seen.Stop == d.proven && d.plan.Confirmed != "none") {
		return nil
	}
	return &capabilityport.ConfirmedStop{
		LifecycleID:         id("a1"),
		StopRevision:        "1",
		PreparationRevision: "0",
	}
}

func (d *bench) Busy() bool    { return d.plan.Busy || d.claimed }
func (d *bench) Claimed() bool { return d.claimed }
func (d *bench) EndChecks()    {}
func (d *bench) Claim() func() {
	if d.Busy() {
		return nil
	}
	d.claimed = true
	return func() { d.claimed = false }
}

// The connector of a row's desktop: the tunnel owner and the session owner
// under the real owner of the connector's stops.

func (d *bench) Binding() *identity.Binding {
	if !(d.plan.Binding != "none") {
		return nil
	}
	return &identity.Binding{
		BuildID:             buildID,
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		ConnectorGeneration: cmp.Or(d.generation, "1"),
	}
}
func (d *bench) close() (connector.Closure, error) {
	if err := d.note("connector:close"); err != nil {
		return connector.Closure{}, err
	}
	if d.plan.Closure == "none" {
		return connector.Closure{}, nil
	}
	recovery := "recovery"
	reply := wire.ComputerConnectorClosed{
		Recovery: &recovery,
		Closed:   true,
		Binding: wire.ComputerConnectorBinding{
			BuildId:             buildID,
			ProfileId:           "profile",
			BackendGeneration:   "backend",
			RuntimeId:           "runtime",
			ConnectorGeneration: "1",
		},
	}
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
	return connector.Closure{
		Closed:      d.plan.Closure != "open",
		OperationID: id("c1"),
		Digest:      hex.EncodeToString(sum[:]),
		Binding: identity.Binding{
			BackendGeneration: reply.Binding.BackendGeneration,
			RuntimeID:         reply.Binding.RuntimeId,
		},
	}, nil
}

type authorityTunnel struct {
	capabilityport.StartTunnel
	d *bench
}

func (c authorityTunnel) State() tunnel.State {
	return tunnel.State{
		Running:    c.d.plan.Running,
		Unresolved: c.d.plan.Unresolved,
	}
}
func (c authorityTunnel) Closing(bool) {}
func (c authorityTunnel) Stop() error  { return c.d.note("connector:stop") }

type session struct {
	capabilityport.StartSession
	d *bench
}

func (s session) Binding() *identity.Binding            { return s.d.Binding() }
func (session) LimitReached(context.Context) *time.Time { return nil }
func (s session) Last() connector.Session {
	binding := s.Binding()
	if binding == nil {
		return connector.Session{}
	}
	return connector.Session{
		Binding: *binding,
		Open:    true,
	}
}
func (s session) Close(context.Context, capabilityport.CloseOrder) (connector.Closure, error) {
	return s.d.close()
}

// onDesktop is what the owner of the stops asks the desktop.
type onDesktop struct {
	capabilityport.StartDesktop
}

func (onDesktop) Facts() host.Facts { return host.Facts{} }

// starts is the real owner of the connector's stops. A start under way and an
// effect of unknown outcome are the row's.
type starts struct {
	*startcap.Capability
	d       *bench
	stopped capabilityport.StartTunnel
}

func (s starts) State() connector.Process {
	return connector.Process{
		Running:    s.stopped.State().Running,
		Starting:   s.d.plan.Starting,
		Unresolved: s.d.plan.Unresolved,
	}
}

// benchSlot is the slot of a row's desktop, which no check asks for here.
type benchSlot struct {
	*bench
	capabilityport.CheckSlot
}

// over composes the owner of the stops of a change over a row's desktop.
func over(d *bench, starting capabilityport.StartLifecycle, stopped capabilityport.StartTunnel, sessions capabilityport.StartSession) starts {
	holder := startcap.New(startcap.Deps{
		Records:     nothingShown{},
		Stops:       unrecorded{d},
		Slot:        d,
		Reservation: reserved{d},
		Lifecycle:   starting,
		Tunnel:      stopped,
		Session:     sessions,
		Desktop:     onDesktop{},
		Shipped:     unshipped{},
		Log:         unlogged{},
		RowIDs:      freshIDs(func() string { return "row" }),
		Now:         time.Now,
	})
	return starts{holder, d, stopped}
}

// unrecorded is the journal as the owner of the stops looks at it, apart from
// the steps the change is recorded to take.
type unrecorded struct {
	*bench
}

func (u unrecorded) Status(context.Context) (journal.StopLedger, error) {
	return journal.StopLedger{}, nil
}
func (unrecorded) ForgetReleasedStop(context.Context) error { return nil }

// reserved is the start owner's view of the reservation the change holds.
type reserved struct {
	d *bench
}

func (r reserved) HoldStart(ctx context.Context) func() {
	return r.d.reservation.HoldStart(ctx)
}
func (r reserved) Held(ctx context.Context) bool {
	return r.d.reservation.Held(ctx)
}
func (r reserved) Stands(ctx context.Context) bool {
	return r.d.reservation.Stands(ctx)
}

// Revision and Prepare complete the lifecycle as a start sees it.
func (d *bench) Revision(context.Context) (connector.StartRevision, error) {
	return connector.StartRevision{
		Lifetime: id("a1"),
		Stop:     d.stops,
	}, nil
}
func (d *bench) Prepare(context.Context, capabilityport.LifecyclePrepareParams) error {
	return errSynthetic
}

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
func (d *bench) handed(members map[string]any) {
	for name, member := range members {
		if member == "" {
			delete(members, name)
		}
	}
	d.journal = append(d.journal, members)
}

func (d *bench) Begin(_ context.Context, asked journal.StopRequest) (*capabilityport.OriginalStopBeginResult, error) {
	d.handed(map[string]any{
		"operationId":         asked.OperationID,
		"requestDigest":       asked.RequestDigest,
		"commandKind":         asked.CommandKind,
		"commandDigest":       asked.CommandDigest,
		"purpose":             asked.Purpose,
		"profileId":           asked.ProfileID,
		"ownerId":             asked.OwnerID,
		"computerId":          asked.ComputerID,
		"workspaceId":         asked.WorkspaceID,
		"root":                asked.Root,
		"consentDigest":       asked.ConsentDigest,
		"expectedRevision":    asked.ExpectedRevision,
		"computerGeneration":  asked.ComputerGeneration,
		"connectorGeneration": asked.ConnectorGeneration,
		"settingsDigest":      asked.SettingsDigest,
		"bootUuid":            asked.BootUUID,
		"hostLifetimeId":      asked.HostLifetimeID,
		"backendGeneration":   asked.BackendGeneration,
		"runtimeId":           asked.RuntimeID,
		"buildId":             asked.BuildID,
		"stopEffectId":        asked.StopEffectID,
		"settingsEffectId":    asked.SettingsEffectID,
		"cleanupEffectId":     asked.CleanupEffectID,
		"childOperationId":    asked.ChildOperationID,
		"childMode":           asked.ChildMode,
		"childIntentDigest":   asked.ChildIntentDigest,
	})
	if err := d.note("admit"); err != nil {
		return nil, err
	}
	asked.RuntimeID, asked.BackendGeneration, asked.BuildID = "runtime", "backend", buildID
	switch d.plan.Mismatch {
	case "runtime":
		asked.RuntimeID = "other"
	case "backend":
		asked.BackendGeneration = "other"
	case "build":
		asked.BuildID = strings.Repeat("b", 64)
	}
	return &capabilityport.OriginalStopBeginResult{
		Entry: journal.StopEntry{
			Request: asked,
			Phase:   journal.StopEffectIntent,
		},
		First: true,
	}, nil
}

func (d *bench) Advance(
	_ context.Context, params capabilityport.AdvanceParams) (journal.StopEntry, error) {
	parentID := params.ParentID
	phase := params.Phase
	closure := params.Closure
	intent := params.Plan
	saved := params.Saved
	cleanup := params.Cleanup

	members := map[string]any{
		"parentOperationId": parentID,
		"phase":             string(phase),
	}
	if closure != nil {
		members["closure"] = map[string]any{
			"effectId":            closure.EffectID,
			"backendGeneration":   closure.BackendGeneration,
			"runtimeId":           closure.RuntimeID,
			"lifecycleId":         closure.LifecycleID,
			"stopRevision":        closure.StopRevision,
			"preparationRevision": closure.PreparationRevision,
			"closureOperationId":  closure.ClosureOperationID,
			"closureDigest":       closure.ClosureDigest,
		}
	}
	if intent != nil {
		members["settingsIntent"] = map[string]any{
			"effectId":            intent.EffectID,
			"expectedRevision":    intent.ExpectedRevision,
			"expectedDigest":      intent.ExpectedDigest,
			"nextRevision":        intent.NextRevision,
			"nextDigest":          intent.NextDigest,
			"computerGeneration":  intent.ComputerGeneration,
			"connectorGeneration": intent.ConnectorGeneration,
			"consentDigest":       intent.ConsentDigest,
		}
	}
	if saved != nil {
		members["settingsAck"] = map[string]any{
			"effectId":            saved.EffectID,
			"revision":            saved.Revision,
			"documentDigest":      saved.DocumentDigest,
			"computerGeneration":  saved.ComputerGeneration,
			"connectorGeneration": saved.ConnectorGeneration,
			"consentDigest":       saved.ConsentDigest,
		}
	}
	if cleanup != nil {
		members["cleanupAck"] = map[string]any{
			"effectId":          cleanup.EffectID,
			"backendGeneration": cleanup.BackendGeneration,
			"runtimeId":         cleanup.RuntimeID,
			"digest":            cleanup.Digest,
		}
	}
	d.handed(members)
	return journal.StopEntry{Phase: phase}, d.note("phase:" + string(phase))
}

func open(t *testing.T, given plan, text string) *bench {
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	d := &bench{
		t:     t,
		root:  root,
		plan:  given,
		hooks: slices.Clone(given.On),
	}
	must(t, os.Mkdir(filepath.Join(root, "state"), 0o700))
	must(t, os.WriteFile(d.file(), []byte(text), 0o600))
	file, err := settingsrepo.Open(filepath.Join(root, "state"))
	must(t, err)
	d.holder = settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:   buildID,
		Documents: documents{file, d},
		IDs:       freshIDs(func() string { return id("aa") }),
	}))
	_ = d.holder.Initialize(context.Background(), false)
	must(t, err)
	at, err := time.Parse(time.RFC3339, "2026-10-04T09:00:00.000Z")
	must(t, err)
	deps := authoritycap.Deps{
		Records:    d.holder,
		Stops:      d,
		Continuity: d,
		Lifecycle:  d,
		Starts:     over(d, d, authorityTunnel{d: d}, session{d: d}),
		Session:    d,
		Slot:       benchSlot{bench: d},
		Resume:     events{},
		Desktop:    d,
		Now:        func() time.Time { return at },
		IDs:        freshIDs(func() string { d.ids++; return id(fmt.Sprintf("%02d", d.ids)) }),
	}
	d.reservation = reservationcap.New(reservationcap.Deps{
		Desktop: deps.Desktop,
		Slot:    deps.Slot,
		Stops:   deps.Stops,
		Starts:  deps.Starts,
		Records: deps.Records,
	})
	deps.Reservation = d.reservation
	d.service = authoritycap.New(deps)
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
	if replayed < 96 {
		t.Fatal("rows are missing", replayed)
	}
}

// expected is the status the desktop's answer stands for, which it has no word
// for: a lost write or an unconfirmed stop is unknown, and a drain that stops
// being current is unknown once the journal was handed its stop.
func expected(c row) authoritycap.Status {
	switch c.R {
	case "ok":
		return authoritycap.Done
	case "throws", "CONNECTOR_STOP_UNCONFIRMED", "SETTINGS_WRITE_FAILED":
		return authoritycap.Unknown
	case "AUTHORITY_CHANGE_IN_PROGRESS":
		if len(c.Journal) != 0 {
			return authoritycap.Unknown
		}
	}
	return authoritycap.Refused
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
		held := d.reservation.HoldStart(ctx)
		if held == nil {
			t.Fatal("start refused")
		}
		defer held()
	}
	value, err := document.Decode(c.Command)
	must(t, err)
	command, _ := value.(*document.Object)
	keyed := command.Text("kind") == "connector.configure"
	result, err := d.service.Change(ctx, authoritycap.ChangeCommand{Command: command}, func(ctx context.Context) (connector.Recorded, error) {
		// The key change's owner asks for the authority itself.
		if keyed {
			refused := d.reservation.ReserveKeyChange(ctx)
			if refused.Release == nil {
				return refused.Recorded, nil
			}
			defer refused.Release()
		}
		must(t, d.note("apply"))
		switch d.plan.Apply {
		case "throws":
			return connector.Recorded{}, errSynthetic
		case "refused":
			return connector.Recorded{
				Status: connector.RecordRefused,
				Code:   "WORKSPACE_NOT_FOUND",
			}, nil
		}
		return connector.Recorded{Status: connector.RecordDone}, nil
	})
	must(t, err)
	answer, wanted := result.Code, c.R
	if result.Status == authoritycap.Done {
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
	if result.Status == authoritycap.Refused && (keyed || !result.Applied) && (len(d.journal) != 0 || d.digest() != before) {
		t.Error("refused although it wrote")
	}
	// No reservation and no slot outlives a change.
	if d.claimed {
		t.Error("the connector's slot is kept")
	}
	acquired := d.reservation.HoldChange(ctx)
	if (acquired == nil) != c.Plan.Held {
		t.Error("unexpected reservation state", acquired != nil)
	}
}

// The journal and the desktop digest the same text alike, and derive one
// approval from one document.
func TestAuthorityDigestRows(t *testing.T) {
	raw, err := os.ReadFile(fixtures + "authority-change-digests.json")
	must(t, err)
	var table struct {
		Cases []struct {
			Name               string
			Command            json.RawMessage
			CommandDigest      string
			RequestDigest      string
			Text               string
			SettingsDigest     string
			ConsentDigest      string
			Approval           map[string]any
			PriorReceiptDigest *string
			RemovalDigest      string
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
				removal := journal.Removal{
					ParentOperationID: id("01"),
					EffectID:          id("04"),
					RootDevice:        "1",
					RootInode:         "2",
				}
				if c.PriorReceiptDigest != nil {
					removal.Prior = *c.PriorReceiptDigest
				}
				if got := removal.Digest(); got != c.RemovalDigest {
					t.Error("removal digest", got)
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
	*lifecyclecap.Capability
	begun func()
}

func (o *overlapped) BeginStop(ctx context.Context) (connector.StartRevision, error) {
	revision, err := o.Capability.BeginStop(ctx)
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
		lifetime := &overlapped{Capability: launchRoot(t, d.root)}
		idle := over(d, lifetime, authorityTunnel{d: d}, session{d: d})
		stops := idle.Capability
		d.reservation = reservationcap.New(reservationcap.Deps{
			Desktop: d,
			Slot:    benchSlot{bench: d},
			Stops:   d,
			Starts:  idle,
			Records: d.holder,
		})
		changes := authoritycap.New(authoritycap.Deps{
			Records:     d.holder,
			Stops:       d,
			Reservation: d.reservation,
			Continuity:  d,
			Lifecycle:   lifetime,
			Starts:      idle,
			Session:     d,
			Slot:        benchSlot{bench: d},
			Resume:      events{},
			Desktop:     d,
			Now:         clock{}.Now,
			IDs:         freshIDs(func() string { return id("01") }),
		})
		d.service = changes
		var stopped capabilityport.ConnectionStopped
		done := make(chan struct{})
		lifetime.begun = func() {
			go func() {
				defer close(done)
				stopped = stops.Stop(ctx, capabilityport.ConnectionStop{Owner: true})
			}()
			synctest.Wait()
		}
		command, err := document.Decode([]byte(`{"kind":"host.verify-codex"}`))
		must(t, err)
		object, _ := command.(*document.Object)
		result, err := changes.Change(ctx, authoritycap.ChangeCommand{Command: object}, func(context.Context) (connector.Recorded, error) {
			return connector.Recorded{Status: connector.RecordDone}, nil
		})
		must(t, err)
		<-done
		if result.Status != authoritycap.Done || stopped.Status != connector.RecordDone {
			t.Fatal(result.Status, result.Code, stopped.Status, stopped.Code)
		}
	})
}

type freshIDs func() string

func (f freshIDs) NewID() string {
	return f()
}

type events struct{}

func (events) Ended(bool) {}

func (events) Moved() {}

func (events) Commanded(context.Context, capabilityport.CommandedParams) {}

// unshipped is an app that carries no tunnel client.
type unshipped struct {
	capabilityport.Admissions
}

func (unshipped) Facts() host.Facts { return host.Facts{} }
