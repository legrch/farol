package audit

import (
	"context"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// retained is every row of the log as it reads now, past all that is held.
func retained(s *Service) []string {
	var out []string
	for _, entry := range s.read(s.current(), writer).Entries {
		out = append(out, string(audit.Marshal(entry)))
	}
	return out
}

// Whatever is written, dropped, rewritten or renamed, over lost answers, more
// pages than one and a backend that starts again, a reader that applies what it
// is answered holds the log as a full read does.
func TestAReaderOfDeltasHoldsTheLog(t *testing.T) {
	for seed := range uint64(4) {
		pick := rand.New(rand.NewPCG(seed, 7)).IntN
		s, store, now := composed(t)
		window, rows, backend := &reader{}, 0, 0
		// Long paths, so that the log and a large delta take several pages.
		long := strings.Repeat("a&<> ", 800)
		add := func(at int) {
			rows++
			appended(t, s, entry(t, rows, map[string]any{"at": start.UnixMilli() + int64(at)}))
			if pick(3) == 0 {
				store.entries[len(store.entries)-1].Target.RelativePath = &long
			}
		}
		for range 150 {
			add(rows)
		}
		rewrite := func(at int) {
			duration := int64(pick(1000))
			store.entries[at].DurationMs = &duration
		}
		writes := []func(){
			func() { add(rows) },
			func() { add(pick(rows)) },
			func() { rewrite(pick(len(store.entries))) },
			func() {
				at := pick(len(store.entries))
				store.entries = slices.Delete(store.entries, at, at+1)
			},
			func() {
				store.entries = store.entries[1+pick(3):]
				add(rows)
			},
			func() {
				for at := range store.entries {
					if pick(2) == 0 {
						rewrite(at)
					}
				}
			},
			func() {
				if pick(4) == 0 {
					for at := range store.entries {
						rewrite(at)
					}
				}
			},
			func() {
				if _, err := s.Label(context.Background(), LabelCommand{Set: true, Workspaces: []Workspace{{ID: "w", Label: strconv.Itoa(pick(3))}}}); err != nil {
					t.Fatal(err)
				}
			},
			func() { store.counters = map[string]audit.Counters{"other": {WriteFailures: int64(pick(3))}} },
			// The files can be told or not.
			func() { store.state = []string{"", "told"}[pick(2)] },
			func() { now.now = start.Add(time.Duration(pick(3)) * time.Second) },
			func() {},
		}
		var seen struct{ unchanged, delta, full, paged, pagedDelta, lost, restarted int }
		for step := range 300 {
			for range 1 + pick(3) {
				writes[pick(len(writes))]()
				if len(store.entries) < 20 {
					for range 100 {
						add(rows)
					}
				}
			}
			if pick(30) == 0 {
				backend++
				seen.restarted++
				s = New(Dependencies{Repository: store, Clock: now, Limits: audit.Kept, Generation: "backend" + strconv.Itoa(backend), Gate: &sync.Mutex{}})
			}
			// Where the state is told it must move with the rows, which this
			// log in memory does not do by itself.
			if store.state != "" {
				store.state = strconv.Itoa(step)
			}
			lost := pick(10) == 0
			got := window.read(t, s, lost)
			switch {
			case lost:
				seen.lost++
				continue
			case got.unchanged:
				seen.unchanged++
			case got.delta:
				seen.delta++
				if got.pages > 1 {
					seen.pagedDelta++
				}
			default:
				seen.full++
				if got.pages > 1 {
					seen.paged++
				}
			}
			if want := retained(s); !slices.Equal(texts(window.rows), want) {
				t.Fatal(seed, step, len(window.rows), len(want))
			}
		}
		if seen.unchanged == 0 || seen.delta < 100 || seen.full == 0 || seen.paged == 0 || seen.pagedDelta == 0 || seen.lost == 0 || seen.restarted == 0 {
			t.Fatalf("seed %d took not every way: %+v", seed, seen)
		}
	}
}
