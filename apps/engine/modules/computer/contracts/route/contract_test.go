package route

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// owners stand in for the two owners: what each was asked, and what it says.
type owners struct {
	shown   settings.SnapshotResult
	saved   settings.Outcome
	refuses string
	code    string
	fails   map[string]bool

	asked   []string
	command string
	route   settings.RouteCommand
	// announced and written are the route in a document that one change was made to.
	announced, written any
	supersedes         bool
	retracted          settings.RetractCommand
}

var errLost = errors.New("private")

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

func (o *owners) Snapshot(context.Context, settings.SnapshotQuery) (*settings.SnapshotResult, error) {
	return &o.shown, o.reached("snapshot")
}
func (o *owners) Route(_ context.Context, command settings.RouteCommand) (*settings.RouteResult, error) {
	o.route = command
	return &settings.RouteResult{Outcome: o.saved}, o.reached("route")
}
func (o *owners) Change(_ context.Context, command settings.ChangeCommand) (*settings.ChangeResult, error) {
	o.written, o.supersedes = applied(command.Edit), command.Supersedes
	return &settings.ChangeResult{Outcome: o.saved}, o.reached("change")
}
func (o *owners) Announce(_ context.Context, command settings.AnnounceCommand) (*settings.AnnounceResult, error) {
	o.announced = applied(command.Change)
	return &settings.AnnounceResult{}, o.reached("announce")
}
func (o *owners) Retract(_ context.Context, command settings.RetractCommand) (*settings.RetractResult, error) {
	o.retracted = command
	return &settings.RetractResult{Code: o.code}, o.reached("retract")
}

// admission is the owner of the authority: it announces, and then applies or
// takes back.
type admission struct{ *owners }

func (a admission) Admit(_ context.Context, query authority.AdmitQuery) (*authority.AdmitResult, error) {
	a.command = string(query.Kind)
	return &authority.AdmitResult{Code: a.refuses}, a.reached("admit")
}
func (a admission) Change(ctx context.Context, command authority.ChangeCommand) (*authority.ChangeResult, error) {
	a.command = string(document.Compact(command.Command))
	if err := a.reached("authority"); err != nil {
		return nil, err
	}
	unmade := command.Announce(ctx)
	if a.refuses != "" {
		return &authority.ChangeResult{Outcome: authority.Outcome{Status: authority.Refused, Code: a.refuses + unmade(true)}}, nil
	}
	recorded, err := command.Apply(ctx)
	if err != nil {
		return &authority.ChangeResult{Outcome: authority.Outcome{Status: authority.Unknown, Code: "SETTINGS_WRITE_FAILED"}}, nil
	}
	return &authority.ChangeResult{Applied: true, Outcome: authority.Outcome{Status: recorded.Status, Code: recorded.Code}}, nil
}

func open() (*Contract, *owners) {
	o := &owners{fails: map[string]bool{}, saved: settings.Outcome{Status: settings.Done}}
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
	if o.announced != any(o.route.Route) || o.command != `{"kind":"host.configure-codex-tasks","workspaceId":"00000000-0000-4000-8000-000000000001"}` {
		t.Error(o.announced, o.command)
	}
	if !slices.Equal(o.asked, []string{"authority", "announce", "route"}) {
		t.Error(o.asked)
	}
	followed := request()
	followed.ThreadID, followed.TurnID = "00000000-0000-4000-8000-000000000004", "turn-1"
	if _, err := c.Record(context.Background(), followed); err != nil || o.route.Route.Text("observeThreadId") != followed.ThreadID || o.route.Route.Text("observeTurnId") != "turn-1" {
		t.Error(string(document.Compact(o.route.Route)))
	}
}

func TestARouteThatIsNoneIsNeverOffered(t *testing.T) {
	for name, change := range map[string]func(*Request){
		"transport": func(r *Request) { r.Transport = "other" }, "socket": func(r *Request) { r.SocketPath = "s" }, "project": func(r *Request) { r.ProjectID = "p" },
		"identity": func(r *Request) { r.Writer = Identity{} }, "sandbox": func(r *Request) { r.Sandbox = "danger-full-access" }, "policy": func(r *Request) { r.ApprovalPolicy = "never" },
		"a turn alone": func(r *Request) { r.TurnID = "turn-1" }, "generation": func(r *Request) { r.HostGeneration = 0 },
	} {
		c, o := open()
		asked := request()
		change(&asked)
		if got, err := c.Record(context.Background(), asked); err != nil || got != (Response{Status: Refused, Code: "SETTINGS_INPUT_INVALID"}) || o.asked != nil {
			t.Error(name, got, err, o.asked)
		}
	}
}

func TestClearForgetsTheRoute(t *testing.T) {
	c, o := open()
	got, err := c.Clear(context.Background())
	if err != nil || got != (Response{Status: Done}) || !o.supersedes || o.written != nil || o.announced != nil || o.command != `{"kind":"host.clear-codex-tasks"}` {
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
		"not admitted":      {func(o *owners) { o.refuses = "NO" }, Response{Refused, "NO"}},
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
	if got, _ := c.Clear(context.Background()); got.Code != "NO+HELD" {
		t.Error("what the owner of the settings holds was not told: ", got)
	}
	o.fails["retract"] = true
	if got, _ := c.Clear(context.Background()); got.Code != "NO" {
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
	var none *settings.Service
	var nobody *authority.Service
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
