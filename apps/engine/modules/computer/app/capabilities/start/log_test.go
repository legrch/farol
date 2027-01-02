package start

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func opened(source, kind string) string { return source + " " + kind + " pending" }

func closedRow(kind string, end connectorEnd) string {
	return fmt.Sprintf("%s %q %v", kind, end.code, end.lost)
}

var (
	failedStart  = connectorEnd{code: string(domain.ErrConnectorStart)}
	unknownStart = connectorEnd{
		code: string(domain.ErrConnectorUnknown),
		lost: true,
	}
)

// sentAndWithdrawn runs a start which is withdrawn while its client starts.
func sentAndWithdrawn(t *testing.T) (*world, *Capability) {
	t.Helper()
	w, s := newWorld(t, "stopped")
	w.hooks["start"] = func() { withdraw(t, w, s) }
	if outcome := run(t, s, connector.StartByOwner); outcome.Code != string(domain.ErrConnectorUnknown) {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	clear(w.hooks)
	w.wrote(t, opened(logOwner, logStart))
	return w, s
}

func signalClosed(t *testing.T, s *Capability) {
	t.Helper()
	s.Signal(context.Background(), capabilityport.ConnectionClosed)
}

// The Stop which overtook a sent start decides the end of its row. The start
// does not wait for that Stop, which waits for the start.
func TestTheStopEndsTheRowOfTheSentStartItOvertook(t *testing.T) {
	for _, kind := range []string{logStart, logRepair} {
		for fails, end := range map[string]connectorEnd{
			"":             failedStart,
			"confirm-stop": unknownStart,
		} {
			t.Run(kind+" "+fails, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w, s := newWorld(t, "stopped")
					intent := connector.StartByOwner
					if kind == logRepair {
						intent = connector.RepairByOwner
						w, s = connected(t)
					}
					var stopped <-chan capabilityport.ConnectionAnswer
					w.hooks["start"] = func() {
						w.answers["confirm-stop"] = fails
						stopped = stopAside(t, s, context.Background(), capabilityport.ConnectionStop{Owner: true})
						synctest.Wait()
					}
					started := run(t, s, intent)
					outcome := <-stopped
					if started.Code != string(domain.ErrConnectorUnknown) || (outcome.Status == connector.RecordDone) != (fails == "") {
						t.Fatal(started.Status, started.Code, outcome.Status, outcome.Code, w.calls())
					}
					stopEnded := connectorEnd{}
					if fails != "" {
						stopEnded = connectorEnd{
							code: string(domain.ErrConnectorStopUnconfirmed),
							lost: true,
						}
					}
					w.wrote(t, opened(logOwner, kind), opened(logOwner, logStop),
						closedRow(logStop, stopEnded), closedRow(kind, end))

					// The row is ended: no later halt or close ends it again.
					clear(w.hooks)
					clear(w.answers)
					stop(t, s, context.Background(), capabilityport.ConnectionStop{Owner: true})
					signalClosed(t, s)
					w.wrote(t, opened(logOwner, logStop), closedRow(logStop, connectorEnd{}))
				})
			})
		}
	}
}

// A halt which did not wait for the start to its end has decided already.
func TestAStartWhichEndsAfterItsHaltStillEndsItsRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s := newWorld(t, "stopped")
		release := make(chan struct{})
		w.hooks["start"] = func() { <-release }
		started := make(chan capabilityport.ConnectionAnswer, 1)
		go func() { started <- run(t, s, connector.StartByOwner) }()
		synctest.Wait()
		ctx, cancel := context.WithCancel(context.Background())
		stopped := stopAside(t, s, ctx, capabilityport.ConnectionStop{Owner: true})
		synctest.Wait()
		cancel()
		unconfirmedStop(t, "a start that does not end in time", <-stopped)
		w.wrote(t, opened(logOwner, logStart), opened(logOwner, logStop),
			closedRow(logStop, connectorEnd{
				code: string(domain.ErrConnectorStopUnconfirmed),
				lost: true,
			}))
		close(release)
		<-started
		w.wrote(t, closedRow(logStart, unknownStart))
	})
}

func TestARowNoStopTookEndsUnknownAtTheClose(t *testing.T) {
	w, s := sentAndWithdrawn(t)
	signalClosed(t, s)
	w.wrote(t, closedRow(logStart, unknownStart))
	signalClosed(t, s)
	w.wrote(t)

	// And where the close came first.
	w, s = newWorld(t, "stopped")
	w.hooks["start"] = func() {
		withdraw(t, w, s)
		signalClosed(t, s)
	}
	run(t, s, connector.StartByOwner)
	w.wrote(t, opened(logOwner, logStart), closedRow(logStart, unknownStart))
}

// A Quit closes the supervision before its Stop halts: that Stop still decides,
// and only a second close gives up on one that never came.
func TestTheCloseOfAQuitLeavesTheRowToItsStop(t *testing.T) {
	w, s := sentAndWithdrawn(t)
	w.closed = true
	signalClosed(t, s)
	w.wrote(t)
	stop(t, s, context.Background(), capabilityport.ConnectionStop{})
	w.wrote(t, opened(logFarol, logStop), closedRow(logStop, connectorEnd{}),
		closedRow(logStart, failedStart))

	w, s = sentAndWithdrawn(t)
	w.closed = true
	signalClosed(t, s)
	signalClosed(t, s)
	w.wrote(t, closedRow(logStart, unknownStart))
}

// The start of the window's folder flow is Farol's.
func TestTheRowSaysWhoAskedForAStart(t *testing.T) {
	for _, row := range []struct {
		command connector.StartIntent
		source  string
	}{
		{connector.StartByOwner, logOwner},
		{connector.ResumeAtLaunch, logFarol},
		{connector.StartAfterChange, logFarol},
	} {
		w, s := newWorld(t, "stopped")
		if outcome := run(t, s, row.command); outcome.Status != connector.RecordDone {
			t.Fatal(outcome)
		}
		w.wrote(t, opened(row.source, logStart), closedRow(logStart, connectorEnd{}))
	}
}

// kept is the log as the rows about the connector reach it.
type kept struct {
	rows []audit.Own
}

func (k *kept) Write(_ context.Context, own audit.Own) { k.rows = append(k.rows, own) }

// reporting is a service that only tells its rows.
func reporting(now func() time.Time) (*Capability, *kept) {
	log, next := &kept{}, 0
	return New(Deps{
		Log: log,
		Now: now,
		RowIDs: freshIDs(func() string {
			next++
			return "00000000-0000-4000-8000-" + strconv.Itoa(100000000000+next)
		}),
	}), log
}

func TestAnOperationHasAPendingRowAndOneObservedRow(t *testing.T) {
	now := time.UnixMilli(1_792_670_400_000)
	s, log := reporting(func() time.Time { return now })
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	ended := s.beginRow(gone, connectorOperation{
		kind:   logStop,
		source: logOwner,
	})
	now = now.Add(1500 * time.Millisecond)
	ended(gone, connectorEnd{})
	ended(gone, connectorEnd{code: "CONNECTOR_STOP_UNCONFIRMED"})
	if len(log.rows) != 2 {
		t.Fatal(len(log.rows))
	}
	begun, observed := log.rows[0], log.rows[1]
	if begun.Outcome != "pending" || begun.Took != 0 || begun.Code != "" || begun.Lifecycle.Phase != "started" {
		t.Fatalf("%+v", begun)
	}
	if observed.Outcome != "done" || observed.Took != 1500*time.Millisecond || observed.Code != "" ||
		observed.Lifecycle.Phase != "observed" || observed.Lifecycle.ID != begun.Lifecycle.ID {
		t.Fatalf("%+v", observed)
	}
}

func TestOnlyAChangeOfHealthIsARow(t *testing.T) {
	s, log := reporting(time.Now)
	for _, sample := range []string{"a healthy", "a failed", "a failed", "a ", "b healthy", "b unknown"} {
		s.sampled(context.Background(), connectorSample{
			runtime: sample[:1],
			state:   sample[2:],
		})
	}
	if len(log.rows) != 2 || log.rows[0].Code != "CONNECTION_HEALTH_FAILED" ||
		log.rows[1].Code != "OPERATION_OUTCOME_UNKNOWN" || log.rows[0].Lifecycle != nil {
		t.Fatalf("%+v", log.rows)
	}
}

// The rows are those the desktop wrote: tests/fixtures/connector-log-cases.json,
// which tests/integration/log holds the log owner to for the desktop's reports.
func TestTheRowsAreThoseTheDesktopWrote(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/connector-log-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Source  string  `json:"source"`
		Kind    string  `json:"kind"`
		Outcome string  `json:"outcome"`
		Code    *string `json:"code"`
		Phase   *string `json:"phase"`
	}
	var fixture struct {
		Schema string `json:"schema"`
		Cases  []struct {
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
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil || fixture.Schema != "farol.connector-log-cases/1" || len(fixture.Cases) == 0 {
		t.Fatal(fixture.Schema, len(fixture.Cases), err)
	}
	for _, each := range fixture.Cases {
		t.Run(each.Name, func(t *testing.T) {
			s, log := reporting(time.Now)
			ctx := context.Background()
			if each.Operation != nil {
				ended := s.beginRow(ctx, connectorOperation{
					kind:   each.Operation.Kind,
					source: each.Operation.Source,
				})
				ended(ctx, connectorEnd{
					code: each.End.Code,
					lost: each.End.Lost,
				})
			}
			for _, sample := range each.Samples {
				s.sampled(ctx, connectorSample{
					runtime: sample.Runtime,
					state:   sample.State,
				})
			}
			var written []row
			for _, own := range log.rows {
				observation, ok := audit.Observed(fields.Marshal(own.Event(time.Now())), nil, nil, s.deps.RowIDs.NewID())
				if !ok {
					t.Fatalf("the log takes no such row: %+v", own)
				}
				entry := observation.Row
				found := row{
					Source:  entry.Source,
					Kind:    entry.Kind,
					Outcome: entry.Outcome,
					Code:    entry.Code,
				}
				if entry.Lifecycle != nil {
					found.Phase = &entry.Lifecycle.Phase
				}
				written = append(written, found)
			}
			if !reflect.DeepEqual(written, each.Rows) {
				got, _ := json.Marshal(written)
				recorded, _ := json.Marshal(each.Rows)
				t.Fatalf("rows\n got %s\nwant %s", got, recorded)
			}
		})
	}
}
