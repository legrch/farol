// The Go writer of the connector's rows replays what the desktop wrote, as
// recorded in tests/fixtures/connector-log-cases.json by
// tests/integration/connector-log-cases.test.ts, into the real operations log.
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

type clock struct{}

func (clock) Now() time.Time { return time.Now() }

func TestTheRowsAreThoseTheDesktopWrote(t *testing.T) {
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
	for _, each := range fixture.Cases {
		t.Run(each.Name, func(t *testing.T) {
			repository := files.New(filepath.Join(t.TempDir(), "operations"), audit.Kept, time.Now)
			log := app.New(app.Dependencies{Repository: repository, Clock: clock{}, Limits: audit.Kept,
				Generation: "generation", Gate: &sync.Mutex{}})
			rows := adapter.NewConnector(log, repository.NewID, time.Now)
			ctx := context.Background()
			if each.Operation != nil {
				ended := rows.Begin(ctx, capability.ConnectorOperation{Kind: each.Operation.Kind, Source: each.Operation.Source})
				ended(ctx, capability.ConnectorEnd{Code: each.End.Code, Lost: each.End.Lost})
			}
			for _, sample := range each.Samples {
				rows.Sampled(ctx, capability.ConnectorSample{Runtime: sample.Runtime, State: sample.State})
			}
			var written []row
			for _, entry := range repository.Read(nil).Entries {
				found := row{Source: entry.Source, Kind: entry.Kind, Outcome: entry.Outcome, Code: entry.Code}
				if entry.Lifecycle != nil {
					found.Phase = &entry.Lifecycle.Phase
				}
				written = append(written, found)
			}
			if !reflect.DeepEqual(written, each.Rows) {
				got, _ := json.Marshal(written)
				want, _ := json.Marshal(each.Rows)
				t.Fatalf("rows\n got %s\nwant %s", got, want)
			}
		})
	}
}
