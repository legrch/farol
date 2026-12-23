// The rows of the operations log about the connector, in the real log. The Go
// writer makes them, and so does the log owner from what the desktop reports:
// tests/fixtures/connector-log-cases.json holds the rows as the desktop once
// wrote them, and tests/fixtures/connector-log-reports.json what it reports now,
// recorded by tests/integration/connector-log-cases.test.ts.
package log_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/modules/computer/app/services/audit"
	adapter "github.com/legrch/farol/modules/computer/desktop/audit"
	"github.com/legrch/farol/modules/computer/domain/audit"
	files "github.com/legrch/farol/modules/computer/infra/repos/audit"
)

type row struct {
	Source  string  `json:"source"`
	Kind    string  `json:"kind"`
	Outcome string  `json:"outcome"`
	Code    *string `json:"code"`
	Phase   *string `json:"phase"`
}

type recorded struct {
	Name      string `json:"name"`
	Operation *struct {
		Source string `json:"source"`
		Kind   string `json:"kind"`
	} `json:"operation"`
	End *struct {
		Code string `json:"code"`
		Lost bool   `json:"lost"`
	} `json:"end"`
	Samples []struct {
		Runtime string `json:"runtime"`
		State   string `json:"state"`
	} `json:"samples"`
	Rows []row `json:"rows"`
}

type clock func() time.Time

func (c clock) Now() time.Time { return c() }

// reportedAt is the time every recorded report carries.
func reportedAt() time.Time { return time.UnixMilli(1_792_670_400_000) }

// cases is the recorded rows with their names.
func cases(t *testing.T) []recorded {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/connector-log-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Schema string     `json:"schema"`
		Cases  []recorded `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil || fixture.Schema != "farol.connector-log-cases/1" || len(fixture.Cases) == 0 {
		t.Fatal(fixture.Schema, len(fixture.Cases), err)
	}
	return fixture.Cases
}

// opened is the log over real files at the time now tells, which its retention
// measures rows against.
func opened(t *testing.T, now clock) (*app.Service, *files.Repository) {
	t.Helper()
	repository := files.New(filepath.Join(t.TempDir(), "operations"), audit.Kept, now)
	return app.New(app.Dependencies{Repository: repository, Clock: now, Limits: audit.Kept,
		Generation: "generation", Gate: &sync.Mutex{}}), repository
}

// same compares what the log holds with the recorded rows.
func same(t *testing.T, repository *files.Repository, want []row) {
	t.Helper()
	var written []row
	for _, entry := range repository.Read(nil).Entries {
		found := row{Source: entry.Source, Kind: entry.Kind, Outcome: entry.Outcome, Code: entry.Code}
		if entry.Lifecycle != nil {
			found.Phase = &entry.Lifecycle.Phase
		}
		written = append(written, found)
	}
	if !reflect.DeepEqual(written, want) {
		got, _ := json.Marshal(written)
		recorded, _ := json.Marshal(want)
		t.Fatalf("rows\n got %s\nwant %s", got, recorded)
	}
}

func TestTheRowsAreThoseTheDesktopWrote(t *testing.T) {
	for _, each := range cases(t) {
		t.Run(each.Name, func(t *testing.T) {
			log, repository := opened(t, time.Now)
			rows := adapter.NewConnector(log, repository.NewID, time.Now)
			ctx := context.Background()
			if each.Operation != nil {
				ended := rows.Begin(ctx, capability.ConnectorOperation{Kind: each.Operation.Kind, Source: each.Operation.Source})
				ended(ctx, capability.ConnectorEnd{Code: each.End.Code, Lost: each.End.Lost})
			}
			for _, sample := range each.Samples {
				rows.Sampled(ctx, capability.ConnectorSample{Runtime: sample.Runtime, State: sample.State})
			}
			same(t, repository, each.Rows)
		})
	}
}

func TestTheDesktopsReportsMakeTheSameRows(t *testing.T) {
	raw, err := os.ReadFile("../../fixtures/connector-log-reports.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Schema string `json:"schema"`
		Cases  []struct {
			Name    string            `json:"name"`
			Reports []json.RawMessage `json:"reports"`
		} `json:"cases"`
	}
	want := cases(t)
	if err := json.Unmarshal(raw, &fixture); err != nil || fixture.Schema != "farol.connector-log-reports/1" || len(fixture.Cases) != len(want) {
		t.Fatal(fixture.Schema, len(fixture.Cases), len(want), err)
	}
	for n, each := range fixture.Cases {
		t.Run(each.Name, func(t *testing.T) {
			if each.Name != want[n].Name {
				t.Fatal("another case:", want[n].Name)
			}
			log, repository := opened(t, reportedAt)
			command := app.AppendCommand{}
			for _, report := range each.Reports {
				command.Items = append(command.Items, app.Item{Event: report})
			}
			if _, err := log.Append(context.Background(), command); err != nil {
				t.Fatal(err)
			}
			same(t, repository, want[n].Rows)
		})
	}
}
