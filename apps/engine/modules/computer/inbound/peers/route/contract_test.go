package route

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// owners stand in for the two owners: what each was asked, and what it says.
type owners struct {
	capability.AuthorityChanges
	capability.Admissions
	capability.AuthorityRecords
	capability.OriginalStops
	capability.AuthorityStarts
	capability.AuthoritySlot
	capability.ExecutionLifecycle
	savedRevision uint64
	shown         settings.Shown
	saved         settings.Outcome
	refuses       string
	code          string
	fails         map[string]bool

	asked   []string
	command string
	route   savedRoute
	// announced is the route, and written the one in a document after the change.
	announced  *document.Object
	written    any
	supersedes bool
	retracted  struct{ Unknown bool }
}

var errLost = errors.New("private")

// savedRoute is what the last SaveRoute carried.
type savedRoute struct {
	Route    *document.Object
	Revision *uint64
	Now      string
}

func (o *owners) reached(call string) error {
	o.asked = append(o.asked, call)
	if o.fails[call] {
		return errLost
	}
	return nil
}

func applied(change func(*document.Object) (*document.Object, error)) any {
	before := document.New(document.Pair{Key: "revision", Value: float64(1)}, document.Pair{Key: "nativeHosts", Value: document.New(document.Pair{Key: "taskRoute", Value: document.New(document.Pair{Key: "old", Value: true})})})
	after, err := change(before)
	if err != nil {
		return err
	}
	return after.Get("nativeHosts.taskRoute")
}

func (o *owners) Snapshot(context.Context) *settings.Shown {
	if o.reached("snapshot") != nil {
		return nil
	}
	return &o.shown
}
func (o *owners) SaveRoute(_ context.Context, route *document.Object, revision uint64, now string) (connector.Recorded, error) {
	o.route = savedRoute{Route: route, Revision: &revision, Now: now}
	if o.savedRevision != revision {
		return connector.Recorded{Status: connector.RecordRefused, Code: invalid}, o.reached("route")
	}
	return o.answer(), o.reached("route")
}
func (o *owners) answer() connector.Recorded {
	return connector.Recorded{Status: map[settings.Status]connector.RecordStatus{
		settings.Done: connector.RecordDone, settings.Refused: connector.RecordRefused, settings.Unknown: connector.RecordUnknown,
	}[o.saved.Status], Code: o.saved.Code}
}
func (o *owners) ForgetRoute(context.Context) (connector.Recorded, error) {
	o.written, o.supersedes = applied(domain.ClearRoute), true
	return o.answer(), o.reached("change")
}
func (o *owners) AnnouncedRoute(route *document.Object) func(context.Context) func(bool) string {
	return func(context.Context) func(bool) string {
		o.announced = route
		_ = o.reached("announce")
		return func(refused bool) string {
			o.retracted = struct{ Unknown bool }{!refused}
			if o.reached("retract") != nil {
				return ""
			}
			return o.code
		}
	}
}
func (o *owners) ByOwner(ctx context.Context) context.Context { return settings.Changes{}.ByOwner(ctx) }
func (o *owners) Facts() host.Facts                           { return host.Facts{} }
func (o *owners) State() connector.Process                    { return connector.Process{} }
func (o *owners) Binding() (wire.Binding, bool)               { return wire.Binding{}, false }
func (o *owners) EndChecks()                                  {}
func (o *owners) Busy() bool                                  { return false }
func (o *owners) Current(context.Context) *document.Object    { return nil }
func (o *owners) Status(context.Context) (journal.StopLedger, error) {
	return journal.StopLedger{}, nil
}
func (o *owners) HasUnconfirmedStop(context.Context) (bool, error) { return false, nil }
func (o *owners) Claim() (func(), bool)                            { return func() {}, true }
func (o *owners) StopIdle(context.Context) (bool, error) {
	return o.refuses == "", o.reached("idle")
}

// admission is the owner of the authority: it announces, and then applies or
// takes back.
type admission struct{ *owners }

func (a admission) Admit(_ context.Context, query authority.AdmitQuery) (*authority.AdmitResult, error) {
	a.command = string(query.Kind)
	return &authority.AdmitResult{Code: a.refuses}, a.reached("admit")
}
func (a admission) service() *authority.Capability {
	return authority.New(authority.Dependencies{
		Reservation: reservationcap.New(reservationcap.Dependencies{}),
		Records:     a.owners, Changes: a.owners, Starts: a.owners, Slot: a.owners, Session: a.owners, Ended: func(bool) {}, Desktop: a.owners, Stops: a.owners, Lifecycle: a.owners,
	})
}

func (a admission) RecordRoute(ctx context.Context, command authority.RecordRouteCommand) (*authority.RecordRouteResult, error) {
	if err := a.reached("authority"); err != nil {
		return nil, err
	}
	return a.service().RecordRoute(ctx, command)
}

func (a admission) ClearRoute(ctx context.Context) (*authority.ClearRouteResult, error) {
	if err := a.reached("authority"); err != nil {
		return nil, err
	}
	return a.service().ClearRoute(ctx)
}

func open() (*Contract, *owners) {
	o := &owners{savedRevision: 1, fails: map[string]bool{}, saved: settings.Outcome{Status: settings.Done}}
	return New(o, admission{o}), o
}

var approvedAt = time.Date(2026, 12, 27, 10, 0, 0, 123_000_000, time.UTC)

// The inputs of the desktop's own tests of the same command.
func request() Request {
	return Request{Revision: 1, Transport: "codex-shared-proxy/v1", SocketPath: "/fixture/codex.sock", ExpectedCodexHome: "/fixture/codex-home",
		WorkspaceID: "00000000-0000-4000-8000-000000000001", ProjectID: "00000000-0000-4000-8000-000000000003", ProjectRoot: "/fixture/project",
		Project: Identity{"5", "10"}, Writer: Identity{"5", "10"}, GitCommonDirectory: "/fixture/project/.git", Sandbox: "read-only", ApprovalPolicy: "on-request",
		ComputerGeneration: 1, HostGeneration: 1, ApprovedAt: approvedAt, ExpiresAt: approvedAt.Add(12 * time.Hour)}
}

const saved = `{"transport":"codex-shared-proxy/v1","socketPath":"/fixture/codex.sock","expectedCodexHome":"/fixture/codex-home",` +
	`"workspaceId":"00000000-0000-4000-8000-000000000001","projectId":"00000000-0000-4000-8000-000000000003",` +
	`"projectRoot":"/fixture/project","projectIdentity":{"device":"5","inode":"10"},"writerIdentity":{"device":"5","inode":"10"},` +
	`"gitCommonDirectory":"/fixture/project/.git","execution":{"sandbox":"read-only","approvalPolicy":"on-request"},"harness":"codex",` +
	`"computerGeneration":1,"hostGeneration":1,"approvedAt":"2026-12-27T10:00:00.123Z","expiresAt":1798408800123}`

func TestTheRecordedRouteIsTheOneTheDesktopSaved(t *testing.T) {
	c, o := open()
	got, err := c.Record(context.Background(), request())
	if err != nil || got != (Response{Status: Done}) {
		t.Fatal(got, err)
	}
	if text := string(document.Compact(o.route.Route)); text != saved || *o.route.Revision != 1 || o.route.Now != "2026-12-27T10:00:00.123Z" {
		t.Error(text, *o.route.Revision, o.route.Now)
	}
	if !reflect.DeepEqual(o.announced, o.route.Route) {
		t.Error(o.announced, o.command)
	}
	if !slices.Equal(o.asked, []string{"authority", "announce", "idle", "route"}) {
		t.Error(o.asked)
	}
	followed := request()
	followed.ThreadID, followed.TurnID = "00000000-0000-4000-8000-000000000004", "turn-1"
	if _, err := c.Record(context.Background(), followed); err != nil || o.route.Route.Text("observeThreadId") != followed.ThreadID || o.route.Route.Text("observeTurnId") != "turn-1" {
		t.Error(string(document.Compact(o.route.Route)))
	}
}

func TestARouteThatIsNoneIsNeverAnnounced(t *testing.T) {
	for name, change := range map[string]func(*Request){
		"transport": func(r *Request) { r.Transport = "other" }, "socket": func(r *Request) { r.SocketPath = "s" }, "project": func(r *Request) { r.ProjectID = "p" },
		"identity": func(r *Request) { r.Writer = Identity{} }, "sandbox": func(r *Request) { r.Sandbox = "danger-full-access" }, "policy": func(r *Request) { r.ApprovalPolicy = "never" },
		"a turn alone": func(r *Request) { r.TurnID = "turn-1" }, "generation": func(r *Request) { r.HostGeneration = 0 },
	} {
		c, o := open()
		asked := request()
		change(&asked)
		if got, err := c.Record(context.Background(), asked); err != nil || got != (Response{Status: Refused, Code: "SETTINGS_INPUT_INVALID"}) || !slices.Equal(o.asked, []string{"authority"}) {
			t.Error(name, got, err, o.asked)
		}
	}
}

func TestAnApprovalOverAnotherRevisionIsRefused(t *testing.T) {
	c, o := open()
	o.savedRevision++
	got, err := c.Record(context.Background(), request())
	if err != nil || got != (Response{Status: Refused, Code: invalid}) || !slices.Equal(o.asked, []string{"authority", "announce", "idle", "route"}) {
		t.Error(got, err, o.asked)
	}
}

func TestClearForgetsTheRoute(t *testing.T) {
	c, o := open()
	got, err := c.Clear(context.Background())
	if err != nil || got != (Response{Status: Done}) || !o.supersedes || o.written != nil || o.announced != nil {
		t.Error(got, err, o.written, o.announced, o.command)
	}
}

// A lost save, or one that failed, is told as what it is and never as saved.
func TestAnswersSayWhatIsKnown(t *testing.T) {
	const lost = "SETTINGS_WRITE_FAILED"
	for name, row := range map[string]struct {
		given func(*owners)
		want  Response
	}{
		"saved with a word": {func(o *owners) { o.saved.Code = "HELD" }, Response{Done, "HELD"}},
		"refused":           {func(o *owners) { o.saved = settings.Outcome{Status: settings.Refused, Code: "NO"} }, Response{Refused, "NO"}},
		"unknown":           {func(o *owners) { o.saved = settings.Outcome{Status: settings.Unknown, Code: lost} }, Response{Unknown, lost}},
		"a silent save":     {func(o *owners) { o.saved = settings.Outcome{} }, Response{Unknown, lost}},
		"a lost save":       {func(o *owners) { o.fails["route"], o.fails["change"] = true, true }, Response{Unknown, lost}},
		"a lost change":     {func(o *owners) { o.fails["authority"] = true }, Response{Unknown, lost}},
		"not admitted":      {func(o *owners) { o.refuses = "NO" }, Response{Refused, "AUTHORITY_CHANGE_IN_PROGRESS"}},
	} {
		for call, change := range map[string]func(*Contract) (Response, error){
			"record": func(c *Contract) (Response, error) { return c.Record(context.Background(), request()) },
			"clear":  func(c *Contract) (Response, error) { return c.Clear(context.Background()) },
		} {
			c, o := open()
			row.given(o)
			if got, err := change(c); err != nil || got != row.want {
				t.Error(name, call, got, err)
			}
			if retracted := slices.Contains(o.asked, "retract"); retracted != (o.refuses != "") || o.retracted.Unknown {
				t.Error(name, call, o.asked, o.retracted)
			}
		}
	}
	c, o := open()
	o.refuses, o.code = "NO", "+HELD"
	if got, _ := c.Clear(context.Background()); got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || o.retracted.Unknown {
		t.Error("a refusal lost its code: ", got)
	}
	o.fails["idle"] = true
	if got, _ := c.Clear(context.Background()); got.Code != "+HELD" || !o.retracted.Unknown {
		t.Error("what the owner of the settings holds was not told: ", got)
	}
	o.fails["retract"] = true
	if got, _ := c.Clear(context.Background()); got.Code != "CONNECTOR_STOP_UNCONFIRMED" {
		t.Error("an answer that was lost was told: ", got)
	}
}

func TestFactsAreOnlyOfASavedDocument(t *testing.T) {
	c, o := open()
	o.shown.Document = document.New(document.Pair{Key: "revision", Value: float64(4)}, document.Pair{Key: "tasks", Value: "policy"})
	got, err := c.Facts(context.Background())
	var facts map[string]any
	if err != nil || got.Revision != 4 || json.Unmarshal(got.Settings, &facts) != nil || facts["status"] != "parsed" || !reflect.DeepEqual(facts["tasks"], "policy") {
		t.Error(got.Revision, string(got.Settings), err)
	}
	for name, change := range map[string]func(*owners){"none": func(o *owners) { o.shown.Document = nil }, "unread": func(o *owners) { o.shown.Unread = true },
		"withheld": func(o *owners) { o.shown.Withheld = true }, "lost": func(o *owners) { o.fails["snapshot"] = true }} {
		c, other := open()
		other.shown.Document = o.shown.Document
		change(other)
		if got, err := c.Facts(context.Background()); err != ErrUnavailable || got.Settings != nil {
			t.Error(name, got, err)
		}
	}
}

func TestAdmitsAsksForAnApproval(t *testing.T) {
	c, o := open()
	o.refuses = "CONNECTOR_STOP_REQUIRED"
	if code, err := c.Admits(context.Background()); err != nil || code != o.refuses || o.command != "host.configure-codex-tasks" {
		t.Error(code, err, o.command)
	}
	o.fails["admit"] = true
	if _, err := c.Admits(context.Background()); err == nil {
		t.Error("a lost look")
	}
}

func TestAnAbsentOwnerRefuses(t *testing.T) {
	_, o := open()
	var none *settings.Capability
	var nobody *authority.Capability
	for name, c := range map[string]*Contract{"nil": nil, "no settings": New(nil, admission{o}), "no authority": New(o, nil), "typed": New(none, admission{o}), "typed authority": New(o, nobody)} {
		ctx := context.Background()
		_, facts := c.Facts(ctx)
		_, admits := c.Admits(ctx)
		_, record := c.Record(ctx, request())
		_, clear := c.Clear(ctx)
		if facts != ErrUnavailable || admits != ErrUnavailable || record != ErrUnavailable || clear != ErrUnavailable {
			t.Error(name, facts, admits, record, clear)
		}
	}
}
