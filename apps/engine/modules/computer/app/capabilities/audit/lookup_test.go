package audit

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

const request = "11111111-2222-4333-8444-555555555555"

var binding = strings.Repeat("a", 64)

func diagnosed(t *testing.T, s *Capability, id int) {
	t.Helper()
	raw := entry(t, id, map[string]any{
		"source":            "ChatGPT",
		"kind":              "computer_workspace_read",
		"outcome":           "refused",
		"code":              "WORKSPACE_PATH_REFUSED",
		"requestId":         request,
		"diagnosticBinding": binding,
		"target":            map[string]any{"relativePath": "a/b"},
		"readDiagnostic":    map[string]any{"stage": "target", "reason": "os_permission_denied"},
	})
	workspace := "ws"
	if answers, _, err := s.Append(context.Background(), "", []audit.Item{{
		Event:     raw,
		Workspace: &workspace,
	}}, nil, nil); err != nil || answers[0] != audit.AppendKept {
		t.Fatal(answers, err)
	}
}

// diagnosis is what a lookup answered.
type diagnosis struct {
	Status string
	Stage  string
	Reason string
}

type lookupCase struct {
	audit.LookupQuery
	authorize func(context.Context) string
}

func looked(t *testing.T, s *Capability, change func(*lookupCase)) diagnosis {
	t.Helper()
	query := lookupCase{LookupQuery: audit.LookupQuery{
		Client:       identity.ChatGPT,
		Writer:       writer,
		RequestID:    request,
		WorkspaceID:  "ws",
		RelativePath: "a/b",
	},
		authorize: func(context.Context) string { return binding }}
	if change != nil {
		change(&query)
	}
	status, stage, reason, err := s.Lookup(context.Background(), query.LookupQuery, query.authorize)
	if err != nil {
		t.Fatal(err)
	}
	return diagnosis{
		Status: status,
		Stage:  stage,
		Reason: reason,
	}
}

func TestOnlyOneRetainedRefusalUnderTheSameAuthorityIsFound(t *testing.T) {
	s, store, _ := composed(t)
	if _, _, err := s.Label(context.Background(), true, []audit.Label{{WorkspaceID: "ws", Label: "Project"}}); err != nil {
		t.Fatal(err)
	}
	if got := looked(t, s, nil); got.Status != audit.NotRetained {
		t.Fatal(got)
	}
	diagnosed(t, s, 1)
	if got := looked(t, s, nil); got != (diagnosis{
		Status: audit.Found,
		Stage:  "target",
		Reason: "os_permission_denied",
	}) {
		t.Fatal(got)
	}
	for name, c := range map[string]struct {
		change func(*lookupCase)
		want   string
	}{
		"other client":      {func(q *lookupCase) { q.Client = identity.ClaudeLocal }, audit.NotRetained},
		"invalid client":    {func(q *lookupCase) { q.Client = "" }, audit.Unavailable},
		"bad request":       {func(q *lookupCase) { q.RequestID = "x" }, audit.Unavailable},
		"no authority":      {func(q *lookupCase) { q.authorize = func(context.Context) string { return "" } }, audit.Unavailable},
		"unknown workspace": {func(q *lookupCase) { q.WorkspaceID = "other" }, audit.Unavailable},
		"a writer lost":     {func(q *lookupCase) { q.Counters = []byte(`{"writeFailures":0,"droppedEntries":1}`) }, audit.Incomplete},
		"another authority": {func(q *lookupCase) {
			q.authorize = func(context.Context) string { return strings.Repeat("b", 64) }
		}, audit.Unavailable},
		"authority withdrawn": {func(q *lookupCase) {
			calls := 0
			q.authorize = func(context.Context) string {
				calls++
				if calls > 1 {
					return ""
				}
				return binding
			}
		}, audit.Unavailable},
	} {
		if got := looked(t, s, c.change); got.Status != c.want {
			t.Error(name, got)
		}
	}
	diagnosed(t, s, 2)
	if got := looked(t, s, nil); got.Status != audit.Incomplete {
		t.Fatal("two matches", got)
	}
	store.entries = store.entries[:1]
	for _, damage := range []func(){func() { store.corrupt = 1 }, func() { store.corrupt, store.incomplete = 0, true }} {
		damage()
		if got := looked(t, s, nil); got.Status != audit.Incomplete {
			t.Fatal("a damaged view proved something", got)
		}
	}
	store.incomplete = false
	s.Limits.Entries = 1
	if got := looked(t, s, nil); got.Status != audit.Incomplete {
		t.Fatal("a cut view proved something", got)
	}
}

func TestTheCountsAWriterHasSavedStandWhereItSendsNone(t *testing.T) {
	s, _, _ := composed(t)
	ctx := context.Background()
	if _, _, err := s.Label(ctx, true, []audit.Label{{WorkspaceID: "ws", Label: "Project"}}); err != nil {
		t.Fatal(err)
	}
	diagnosed(t, s, 1)
	if _, err := s.Flush(ctx, writer, []byte(`{"writeFailures":0,"droppedEntries":1}`)); err != nil {
		t.Fatal(err)
	}
	if got := looked(t, s, nil); got.Status != audit.Incomplete {
		t.Fatal("a stored loss was left out", got)
	}
	// What it sends replaces what is stored.
	if got := looked(t, s, func(q *lookupCase) { q.Counters = []byte(`{"writeFailures":0}`) }); got.Status != audit.Found {
		t.Fatal(got)
	}
}
