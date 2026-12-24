package catalogue_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/catalogue"
)

const planJSON = `{"models":[{"slug":"fixture-model","display_name":"Fixture Model","visibility":"list","supported_reasoning_levels":[{"effort":"deliberate"}],"default_reasoning_level":"deliberate"}]}`

const appJSON = `{"data":[{"id":"ui-id","model":"fixture-model","displayName":"Fixture Model","hidden":false,"supportedReasoningEfforts":[{"reasoningEffort":"deliberate","description":"Fixture effort"}],"defaultReasoningEffort":"deliberate"}],"nextCursor":null}`

func scope(backend selection.Backend) selection.Scope {
	provider := "openai"
	if backend == selection.CodexTask {
		provider = "codex"
	}
	if backend == selection.BrowserChat {
		provider = "farol"
	}
	return selection.Scope{Route: selection.Route{Provider: provider, Backend: backend, Billing: selection.Plan}, AccountID: "fixture-account-A"}
}

func caps() selection.Capabilities {
	return selection.Capabilities{Text: selection.Yes, Image: selection.No, Tools: selection.No, Revision: "fixture-capability-1", Provenance: "controlled-product-profile"}
}

type transport struct {
	pages  []catalogue.Page
	calls  int
	err    error
	cancel context.CancelFunc
}

func (f *transport) List(_ context.Context, _ selection.Scope, _ string) (catalogue.Page, error) {
	f.calls++
	if f.cancel != nil {
		f.cancel()
	}
	if f.err != nil {
		return catalogue.Page{}, f.err
	}
	if f.calls > len(f.pages) {
		return catalogue.Page{}, errors.New("fixture network unavailable")
	}
	return f.pages[f.calls-1], nil
}

func read(t *testing.T, backend selection.Backend, raw string) selection.Snapshot {
	t.Helper()
	s := scope(backend)
	source := selection.SIWC
	if backend == selection.CodexTask {
		source = selection.AppServer
	}
	f := &transport{pages: []catalogue.Page{{Scope: s, Body: []byte(raw)}}}
	out, err := catalogue.Read(context.Background(), f, s, source, catalogue.Stamp{Epoch: 1, Revision: "fixture-catalogue-1", ObservedAtMillis: 10, ExpiresAtMillis: 100})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDeclaredSourceMappingPreservesUnknowns(t *testing.T) {
	for _, backend := range []selection.Backend{selection.PlanInference, selection.CodexTask} {
		raw := planJSON
		if backend == selection.CodexTask {
			raw = appJSON
		}
		out := read(t, backend, raw)
		if len(out.Entries) != 1 || out.Entries[0].Slug != "fixture-model" || out.Entries[0].DefaultEffort != "deliberate" || out.Entries[0].Capabilities.Text != selection.Unknown {
			t.Fatalf("unexpected mapping: %+v", out)
		}
		if _, err := selection.Resolve(out, out.Scope, 11, selection.Request{Slug: "fixture-model", Requirements: selection.Requirements{Text: true}}); err == nil {
			t.Fatal("catalogue alone granted text support")
		}
	}
	raw := `{"models":[{"slug":"fixture-model","display_name":"Fixture Model","visibility":"list","unknown":{"safe":true}}]}`
	out := read(t, selection.PlanInference, raw)
	if len(out.Entries[0].Efforts) != 0 || out.Entries[0].DefaultEffort != "" {
		t.Fatal("invented effort metadata")
	}
	if _, err := catalogue.ParseSIWC([]byte(appJSON)); err == nil {
		t.Fatal("accepted App Server as account-specific SIWC")
	}
	emptyLabel := read(t, selection.CodexTask, strings.Replace(appJSON, `"displayName":"Fixture Model"`, `"displayName":""`, 1))
	if emptyLabel.Entries[0].DisplayName != "fixture-model" {
		t.Fatal("empty display label did not preserve runtime name")
	}
}

func TestHostileDeclaredCatalogues(t *testing.T) {
	vectors := []string{
		`{"models":[],"models":[]}`, planJSON + ` {}`, `{"models":null}`,
		strings.Replace(planJSON, `"visibility":"list"`, `"visibility":"surprise"`, 1),
		strings.Replace(planJSON, `"slug":"fixture-model"`, `"slug":"fixture model"`, 1),
		strings.Replace(planJSON, `"display_name":"Fixture Model"`, `"display_name":"bad\nlabel"`, 1),
		strings.Replace(planJSON, `"default_reasoning_level":"deliberate"`, `"default_reasoning_level":"max"`, 1),
		`{"models":[{"slug":"m","display_name":"M","visibility":"list"},{"slug":"m","display_name":"M","visibility":"list"}]}`,
		`{"models":[],"unknown":` + strings.Repeat(`[`, 18) + `0` + strings.Repeat(`]`, 18) + `}`,
		`{"models":[],"unknown":"` + strings.Repeat(`x`, 4097) + `"}`,
		strings.Repeat(" ", catalogue.MaxBytes+1),
	}
	for n, v := range vectors {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			if _, err := catalogue.ParseSIWC([]byte(v)); err == nil {
				t.Fatal("accepted hostile/invalid boundary")
			}
		})
	}
	for _, v := range []string{
		strings.Replace(appJSON, `"nextCursor":null`, `"nextCursor":42`, 1),
		strings.Replace(appJSON, `,"nextCursor":null`, "", 1),
		strings.Replace(appJSON, `"defaultReasoningEffort":"deliberate"`, `"defaultReasoningEffort":"max"`, 1),
		strings.Replace(appJSON, `"hidden":false`, `"hidden":"false"`, 1),
	} {
		if _, err := catalogue.ParseAppServer([]byte(v)); err == nil {
			t.Fatal("accepted invalid App Server response")
		}
	}
}

func TestCatalogueRowBoundsAndDuplicates(t *testing.T) {
	rows := make([]string, catalogue.MaxRows)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"slug":"m%d","display_name":"Model","visibility":"list"}`, i)
	}
	if out, err := catalogue.ParseSIWC([]byte(`{"models":[` + strings.Join(rows, ",") + `]}`)); err != nil || len(out.Entries) != catalogue.MaxRows {
		t.Fatalf("bounded catalogue: %d %v", len(out.Entries), err)
	}
	for _, extra := range []string{rows[0], `{"slug":"extra","display_name":"Model","visibility":"list"}`} {
		if _, err := catalogue.ParseSIWC([]byte(`{"models":[` + strings.Join(append(rows, extra), ",") + `]}`)); err != catalogue.Invalid {
			t.Fatal("accepted overlarge/duplicate catalogue")
		}
	}
	row := strings.TrimSuffix(strings.TrimPrefix(appJSON, `{"data":[`), `],"nextCursor":null}`)
	appRows := make([]string, catalogue.PageRows)
	for i := range appRows {
		appRows[i] = strings.Replace(strings.Replace(row, `"ui-id"`, fmt.Sprintf(`"id-%d"`, i), 1), `"fixture-model"`, fmt.Sprintf(`"m%d"`, i), 1)
	}
	if out, err := catalogue.ParseAppServer([]byte(`{"data":[` + strings.Join(appRows, ",") + `],"nextCursor":null}`)); err != nil || len(out.Entries) != catalogue.PageRows {
		t.Fatalf("bounded page: %v", err)
	}
	if _, err := catalogue.ParseAppServer([]byte(`{"data":[` + strings.Join(append(appRows, row), ",") + `],"nextCursor":null}`)); err != catalogue.Invalid {
		t.Fatal("accepted overlarge page")
	}
}

func FuzzDeclaredCatalogue(f *testing.F) {
	for _, raw := range []string{planJSON, appJSON, `{"models":[]}`, `{"data":[],"nextCursor":null}`, `{"models":[],"unknown":{"safe":true}}`, `{"models":[],"models":[]}`} {
		f.Add([]byte(raw))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		for _, v := range []struct {
			parse   func([]byte) (catalogue.Rows, error)
			backend selection.Backend
			source  selection.Source
		}{{catalogue.ParseSIWC, selection.PlanInference, selection.SIWC}, {catalogue.ParseAppServer, selection.CodexTask, selection.AppServer}} {
			out, err := v.parse(raw)
			if err != nil {
				if err != catalogue.Invalid {
					t.Fatalf("unclassified parse error: %v", err)
				}
				if len(out.Entries) != 0 {
					t.Fatal("partial rows escaped error")
				}
				continue
			}
			s := selection.Snapshot{Scope: scope(v.backend), Source: v.source, Epoch: 1, Revision: "fixture", ObservedAtMillis: 10, ExpiresAtMillis: 100, Complete: true, Entries: out.Entries}
			if err := selection.ValidateSnapshot(s); err != nil {
				t.Fatalf("parser accepted unusable snapshot: %v", err)
			}
			for _, entry := range out.Entries {
				if entry.Capabilities.Text != selection.Unknown || entry.Capabilities.Image != selection.Unknown || entry.Capabilities.Tools != selection.Unknown {
					t.Fatal("parser inferred capability")
				}
			}
			// A successful reader must preserve the parsed account-correlated rows.
			if out.NextCursor == "" {
				tr := &transport{pages: []catalogue.Page{{Scope: s.Scope, Body: raw}}}
				got, err := catalogue.Read(context.Background(), tr, s.Scope, s.Source, catalogue.Stamp{Epoch: 1, Revision: "fixture", ObservedAtMillis: 10, ExpiresAtMillis: 100})
				if err != nil || len(got.Entries) != len(out.Entries) {
					t.Fatalf("reader/parser disagree: %v", err)
				}
			}
			if _, err := json.Marshal(out); err != nil {
				t.Fatal(err)
			}
		}
	})
}
