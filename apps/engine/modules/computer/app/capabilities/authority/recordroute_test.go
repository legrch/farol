package authority

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

type routeWriter struct {
	*world
	revision  uint64
	announced *document.Object
	code, now string
	unknown   bool
}

func (r *routeWriter) Announce(ctx context.Context, change request.Change) func(bool) string {
	r.note(ctx, "announce")
	// What is announced is the route the change leaves, none for a removal.
	held := document.New(document.Pair{Key: "revision", Value: float64(1)}, document.Pair{Key: "nativeHosts",
		Value: document.New(document.Pair{Key: "taskRoute", Value: document.New()})})
	left, err := change.Decided()(held)
	if err != nil {
		panic(err)
	}
	r.announced, _ = left.Get("nativeHosts.taskRoute").(*document.Object)
	_ = r.reached("announce")
	return func(refused bool) string {
		r.note(ctx, "retract")
		r.unknown = !refused
		if r.reached("retract") != nil {
			return ""
		}
		return r.code
	}
}

func (r *routeWriter) SaveRoute(ctx context.Context, route *document.Object, revision uint64, now string) connector.Recorded {
	r.note(ctx, "save")
	r.now = now
	if r.reached("save") != nil {
		return connector.Recorded{}
	}
	if revision != r.revision {
		return connector.Recorded{Status: Refused, Code: codeInput}
	}
	return connector.Recorded{Status: Done}
}

// Record is the removal of the route.
func (r *routeWriter) Record(ctx context.Context, change request.Change) connector.Recorded {
	if change.Kind != "clearCodexRoute" || !change.Supersedes {
		panic("another change than the removal of the route")
	}
	r.note(ctx, "clear")
	if r.reached("clear") != nil {
		return connector.Recorded{}
	}
	return connector.Recorded{Status: Done}
}

func recordsRoute(t *testing.T) (*Capability, *routeWriter) {
	s, w := open(t)
	w.saved = nil
	writes := &routeWriter{world: w, revision: 1}
	s.deps.Records = writes
	return s, writes
}

func TestRecordRouteUsesTheApprovedRevisionOnce(t *testing.T) {
	approved := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	folder := settings.RouteIdentity{Device: "5", Inode: "10"}
	asked := RecordRouteCommand{Route: settings.TaskRoute{Revision: 1, Transport: "codex-shared-proxy/v1", SocketPath: "/fixture/codex.sock", ExpectedCodexHome: "/fixture/home",
		WorkspaceID: "00000000-0000-4000-8000-000000000001", ProjectID: "00000000-0000-4000-8000-000000000003", ProjectRoot: "/fixture/project",
		Project: folder, Writer: folder, GitCommonDirectory: "/fixture/project/.git", Sandbox: "read-only", ApprovalPolicy: "on-request",
		ComputerGeneration: 1, HostGeneration: 1, ApprovedAt: approved, ExpiresAt: approved.Add(time.Hour)}}
	for name, row := range map[string]struct {
		revision uint64
		lost     bool
		status   Status
		code     string
	}{
		"exact":            {1, false, Done, ""},
		"another revision": {2, false, Refused, codeInput},
		"lost write":       {1, true, Unknown, codeWrite},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := recordsRoute(t)
			w.revision, w.failures["save"] = row.revision, row.lost
			got, err := s.RecordRoute(context.Background(), asked)
			if err != nil || got.Status != row.status || got.Code != row.code || string(document.Compact(w.announced)) != string(document.Compact(asked.Route.Document())) || w.now != "2026-12-27T10:00:00.000Z" ||
				!slices.Equal(w.asked, []string{"status", "announce", "begin", "confirm", "save"}) ||
				!slices.Equal(w.marked, []string{"announce", "save"}) || len(w.commanded) != 0 {
				t.Fatal(got, err, w.asked, w.marked, w.commanded, w.announced)
			}
		})
	}
}

func TestARouteThatIsNoneAsksForNothing(t *testing.T) {
	s, w := recordsRoute(t)
	got, err := s.RecordRoute(context.Background(), RecordRouteCommand{Route: settings.TaskRoute{Revision: 1}})
	if err != nil || got.Status != Refused || got.Code != codeInput || w.announced != nil || len(w.asked) != 0 {
		t.Fatal(got, err, w.asked)
	}
}
