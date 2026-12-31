package publication

import (
	"context"
	"reflect"
	"testing"
	"time"

	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	"github.com/legrch/farol/apps/engine/modules/task/infra/settings"
)

// published settings with no route, in the closed form Computer says them in.
func agentSettings(tasks, host string) []byte {
	return []byte(`{"status":"parsed","tasks":` + tasks + `,"nativeHosts":{"generation":"4","route":null,"host":` + host + `},` +
		`"computer":{"computerId":"computer","generation":"9","workspaces":[]},"setup":{"verified":null,"reachable":"unknown","outcomeUnknown":false}}`)
}

const agentHost = `{"executablePath":"/opt/codex","executableSha256":"digest","version":"1.0.0","protocol":"p","schemaSha256":"s","localVerification":null}`

// carriedFor is a publication of what Carry makes of the settings and the
// approval, with no route joined.
func carriedFor(t *testing.T, snapshot []byte, approval approvalct.Response) *scripted {
	t.Helper()
	carrier := Carrier{Join: joinFunc(func(context.Context, *publication.Facts, publication.Grant) (*publication.Publication, *publication.Read, error) {
		return nil, nil, nil
	})}
	carried, err := carrier.Carry(context.Background(), &sourcect.Facts{Settings: snapshot}, approval)
	if err != nil {
		t.Fatal(err)
	}
	source, _ := selected()
	source.current.Carried, source.current.ExpiresAt = carried, approval.ExpiresAt
	return source
}

func agentApproval() approvalct.Response {
	return approvalct.Response{FullShell: true, Generation: 9, ExpiresAt: time.Unix(1900000000, 0),
		Workspaces: []approvalct.Workspace{{WorkspaceID: "work", Root: "/work", Access: "write"}},
		Excluded:   []string{"other"}}
}

func agents(source *scripted) Agents {
	return Agents{Publication: New(source, admitted), Settings: settings.JSONDecoder{},
		Now: func() time.Time { return time.Unix(1000, 0) }}
}

func TestFactsNeedNoRoute(t *testing.T) {
	source := carriedFor(t, agentSettings(`{"a":1}`, agentHost), agentApproval())
	got, err := agents(source).Facts(context.Background())
	want := publication.AgentFacts{Grant: publication.Grant{FullShell: true, Generation: 9, ExpiresAt: time.Unix(1900000000, 0),
		Workspaces: []publication.GrantWorkspace{{WorkspaceID: "work", Root: "/work", Access: "write"}}, Excluded: []string{"other"}},
		HostGeneration: 4, Host: codex.Expected{Path: "/opt/codex", SHA256: "digest"}, Policy: []byte(`{"a":1}`)}
	if err != nil || !reflect.DeepEqual(got, want) || source.visits != 1 {
		t.Fatal(got, err, source.visits)
	}
	// The route's own read still has nothing to answer.
	if _, _, err := New(source, admitted).Current(context.Background(), "host", "/private/scratch"); err != task.ErrUnavailable {
		t.Fatal("a route was invented", err)
	}
}

func TestFactsWithoutAHostOrAPolicyAreZero(t *testing.T) {
	got, err := agents(carriedFor(t, agentSettings("null", "null"), agentApproval())).Facts(context.Background())
	if err != nil || got.Host != (codex.Expected{}) || got.Policy != nil || got.HostGeneration != 4 || got.Grant.Generation != 9 {
		t.Fatal(got, err)
	}
}

func TestFactsAreTheCallersOwnCopies(t *testing.T) {
	approval := agentApproval()
	snapshot := agentSettings(`{"a":1}`, agentHost)
	reader := agents(carriedFor(t, snapshot, approval))
	first, err := reader.Facts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want, err := reader.Facts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	first.Grant.Workspaces[0].Access, first.Grant.Excluded[0], first.Policy[0] = "read", "changed", '['
	approval.Workspaces[0].Access, approval.Excluded[0], snapshot[0] = "read", "changed", '['
	if got, err := reader.Facts(context.Background()); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
}

// The expiry is that of the live publication, which a renewal moves at the same
// generation; what was published with the settings is not asked.
func TestFactsCarryTheLiveExpiry(t *testing.T) {
	source := carriedFor(t, agentSettings("null", "null"), agentApproval())
	source.current.ExpiresAt = time.Unix(2000, 0)
	got, err := agents(source).Facts(context.Background())
	if err != nil || !got.Grant.ExpiresAt.Equal(time.Unix(2000, 0)) {
		t.Fatal(got, err)
	}
}

func TestFactsRefuseAnExpiredApprovalUntilItIsRenewed(t *testing.T) {
	source := carriedFor(t, agentSettings("null", "null"), agentApproval())
	reader := agents(source)
	now := time.Unix(1000, 0)
	reader.Now = func() time.Time { return now }
	source.current.ExpiresAt = time.Unix(2000, 0)
	for _, step := range []struct {
		at, expires int64
		want        error
	}{
		{1999, 2000, nil}, {2000, 2000, task.ErrUnavailable}, {2001, 2000, task.ErrUnavailable},
		{2001, 3000, nil}, {3000, 3000, task.ErrUnavailable},
	} {
		now, source.current.ExpiresAt = time.Unix(step.at, 0), time.Unix(step.expires, 0)
		got, err := reader.Facts(context.Background())
		if err != step.want || err == nil && (got.Grant.Generation != 9 || got.Grant.ExpiresAt.Unix() != step.expires) {
			t.Fatal(step, got, err)
		}
	}
}

func TestFactsOfAJournalOnlyPublicationRefuse(t *testing.T) {
	approval := agentApproval()
	approval.FullShell, approval.JournalOnly = false, true
	got, err := agents(carriedFor(t, agentSettings("null", "null"), approval)).Facts(context.Background())
	if err != nil || got.Refusal() != "TASK_UNAVAILABLE" {
		t.Fatal(got, err)
	}
}

func TestFactsRefuseEachUnreadableVisit(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*scripted)
		want   error
	}{
		"unknown":     {func(s *scripted) { s.current.Unknown = true }, task.ErrUnknown},
		"exhausted":   {func(s *scripted) { s.current.Exhausted = true }, task.ErrUnavailable},
		"withdrawn":   {func(s *scripted) { s.current.Withdrawing = true }, task.ErrUnavailable},
		"unpublished": {func(s *scripted) { s.current = publicationct.Current{Revision: 3} }, task.ErrUnavailable},
		"replaced":    {func(s *scripted) { s.current.Revision++ }, task.ErrUnavailable},
		"no facts":    {func(s *scripted) { s.current.Carried = &Selection{} }, task.ErrUnavailable},
		"incomplete":  {func(s *scripted) { s.incomplete = publicationct.ErrUnavailable }, task.ErrUnavailable},
		"absent":      {func(s *scripted) { s.absent = true }, task.ErrUnavailable},
		"other owner": {func(s *scripted) { s.visited = func() { s.identity.OwnerID = "other" } }, task.ErrIdentity},
	} {
		source := carriedFor(t, agentSettings("null", "null"), agentApproval())
		c.change(source)
		if got, err := agents(source).Facts(context.Background()); err != c.want || !reflect.DeepEqual(got, publication.AgentFacts{}) {
			t.Error(name, got, err)
		}
	}
}

func TestFactsRefuseBeforeAVisitAndOnUnreadableSettings(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	source := carriedFor(t, agentSettings("null", "null"), agentApproval())
	for name, c := range map[string]struct {
		reader Agents
		ctx    context.Context
	}{
		"cancelled":  {agents(source), cancelled},
		"no context": {agents(source), nil},
		"no decoder": {Agents{Publication: New(source, admitted), Now: time.Now}, context.Background()},
		"no root":    {Agents{Settings: settings.JSONDecoder{}, Now: time.Now}, context.Background()},
		"no clock":   {Agents{Publication: New(source, admitted), Settings: settings.JSONDecoder{}}, context.Background()},
	} {
		if _, err := c.reader.Facts(c.ctx); err != task.ErrUnavailable {
			t.Error(name, err)
		}
	}
	if source.visits != 0 {
		t.Fatal("a refused caller visited the publication", source.visits)
	}
	if _, err := agents(carriedFor(t, []byte("{}"), agentApproval())).Facts(context.Background()); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}
