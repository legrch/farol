package audit

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	auditcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	auditrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/audit"
	"github.com/legrch/farol/pkg/envelope"
)

func TestOnlyTheHostsClosingFlushBeginsTheCoresStop(t *testing.T) {
	store := &memory{}
	log := openedWith(t, composed(store))
	request := `{"writer":"` + writer + `"`
	entries := func() (phases []string) {
		store.mu.Lock()
		defer store.mu.Unlock()
		for _, each := range store.entries {
			phases = append(phases, each.Kind+" "+each.Lifecycle.Phase+" "+each.Outcome)
		}
		return phases
	}
	call(t, log.SocketFor(identity.ChatGPT, nil), "operation.log.flush", request+`,"closing":true}`)
	call(t, log.Host(), "operation.log.flush", request+`}`)
	log.Stopped(true)
	if got := entries(); got != nil {
		t.Fatal(got)
	}
	for range 2 {
		if status, code, _ := call(t, log.Host(), "operation.log.flush", request+`,"closing":true}`); status != "ok" {
			t.Fatal(status, code)
		}
	}
	log.Stopped(true)
	log.Stopped(false)
	if got := entries(); !slices.Equal(got, []string{"hub.stop started pending", "hub.stop observed done"}) {
		t.Fatal(got)
	}
}

func TestAStalledLogLeavesOnlyTheStartOfTheStop(t *testing.T) {
	store := blocked{
		memory:  &memory{},
		entered: make(chan struct{}, 4),
		release: make(chan struct{}),
	}
	defer close(store.release)
	log := openedWith(t, composed(store))
	log.bound(50 * time.Millisecond)
	if status, code, _ := call(t, log.Host(), "operation.log.flush", `{"writer":"`+writer+`","closing":true}`); status != "unknown" || code != stalled {
		t.Fatal(status, code)
	}
	began := time.Now()
	log.Stopped(true)
	if time.Since(began) > 2*time.Second || len(store.entered) != 1 {
		t.Fatal("the stop waited for a stalled log")
	}
}

// over is a process that has always ended. It tells that it was asked.
type over struct {
	asked chan struct{}
}

func (o over) ProcessEnd(_ context.Context, reference audit.Reference) (audit.Fact, bool) {
	o.asked <- struct{}{}
	code := uint32(0)
	return audit.Fact{
		Client:      identity.ChatGPT,
		OperationID: reference.OperationID,
		BuildID:     reference.BuildID,
		RuntimeID:   reference.RuntimeID,
		ExitCode:    &code,
		Facts: audit.Facts{
			RootWaited:        true,
			OutputDrained:     true,
			GroupCleanup:      "confirmed",
			DescendantCleanup: "confirmed",
		},
	}, true
}

func TestAnEndIsObservedAfterThePublisherFlushedAndBeforeTheStop(t *testing.T) {
	store := &memory{}
	ended := over{asked: make(chan struct{}, 8)}
	served := auditcap.New(auditcap.Deps{
		Repository: store,
		Ends:       ended,
		Clock:      clock{},
		Limits:     audit.Kept,
		Generation: "generation",
		Gate:       &sync.Mutex{},
	})
	log := openedWith(t, served)
	host, socket := log.Host(), log.SocketFor(identity.ChatGPT, nil)
	request := `{"writer":"` + writer + `"`
	ok := func(methods map[string]envelope.Method, method, body string) {
		t.Helper()
		if status, code, _ := call(t, methods, method, body); status != "ok" {
			t.Fatal(method, status, code)
		}
	}
	ok(host, "operation.log.labels", `{"workspaces":[{"id":"ws","label":"Docs"}]}`)
	// The publisher flushes and does not close: the work goes on.
	ok(host, "operation.log.flush", request+`}`)
	started := `{"at":1790000000000,"source":"ChatGPT","kind":"computer_shell_start","target":{},"durationMs":1,"stated":{"outcome":"unknown","code":"PROCESS_OUTCOME_UNKNOWN"},` +
		`"execution":{"operationRef":{"owner":"computer.process","operationId":"op","buildId":"build","runtimeId":"runtime","backendGeneration":"generation","binding":"requested"},"subjectRef":null,"requestedAt":1790000000000}}`
	if status, _, got := call(t, socket, "operation.log.append", request+`,"entries":[{"workspaceId":"ws","event":`+started+`}]}`); status != "ok" || text(got) != `{"entries":["kept"],"saved":true}` {
		t.Fatal(status, text(got))
	}
	log.ticks <- time.Time{}
	<-ended.asked
	// The closing flush waits for the turn in progress.
	ok(host, "operation.log.flush", request+`,"closing":true}`)
	log.Close()
	log.Stopped(true)
	var got []string
	for _, each := range store.entries {
		got = append(got, each.Kind+" "+each.Outcome)
	}
	if !slices.Equal(got, []string{"computer_shell_start unknown", "computer.process.terminal done", "hub.stop pending", "hub.stop done"}) {
		t.Fatal(got)
	}
	if label := store.entries[0].Target.Workspace; label == nil || *label != "Docs" {
		t.Fatalf("%+v", store.entries[0].Target)
	}
}

func TestTheStopsOwnEntriesKeepTheLogWithinItsLimits(t *testing.T) {
	for _, limited := range []string{"entries", "bytes"} {
		t.Run(limited, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "operations")
			limits := audit.Kept
			// Each record has a segment of its own.
			limits.SegmentBytes = 1
			// Segments are ordered by their names' times where entries tie.
			var ticks atomic.Int64
			now := func() time.Time { return clock{}.Now().Add(time.Duration(ticks.Add(1)) * time.Millisecond) }
			on := func() opened {
				return openedWith(t, auditcap.New(auditcap.Deps{
					Repository: auditrepo.New(directory, limits, now),
					Clock:      clock{},
					Limits:     limits,
					Gate:       &sync.Mutex{},
				}))
			}
			appended := func(log opened) {
				for range 4 {
					if status, code, _ := call(t, log.Host(), "operation.log.append", `{"writer":"`+writer+`","entries":[{"event":`+entry+`}]}`); status != "ok" {
						t.Fatal(status, code)
					}
				}
			}
			appended(on())
			held := func() (size int64, records int, stops []string) {
				segments, err := filepath.Glob(filepath.Join(directory, "*.jsonl"))
				if err != nil {
					t.Fatal(err)
				}
				for _, name := range segments {
					data, err := os.ReadFile(name)
					if err != nil {
						t.Fatal(err)
					}
					index, err := os.ReadFile(name + ".index.json")
					if err != nil || !bytes.Contains(index, []byte(`"count":1}`)) {
						t.Fatal("no current index", name, string(index), err)
					}
					size += int64(len(data) + len(index))
					records += bytes.Count(data, []byte{'\n'})
					if bytes.Contains(data, []byte(`"hub.stop"`)) {
						stops = append(stops, name)
					}
				}
				return size, records, stops
			}
			if limited == "entries" {
				limits.Entries = 4
			} else {
				limits.Bytes, _, _ = held()
			}
			log := on()
			if status, code, _ := call(t, log.Host(), "operation.log.flush", `{"writer":"`+writer+`","closing":true}`); status != "ok" {
				t.Fatal(status, code)
			}
			log.Close()
			log.Stopped(true)
			size, records, stops := held()
			if len(stops) != 2 {
				t.Fatal("stop entries", stops)
			}
			if limited == "entries" && records > limits.Entries || limited == "bytes" && size > limits.Bytes {
				t.Fatal(records, limits.Entries, size, limits.Bytes)
			}
		})
	}
}
