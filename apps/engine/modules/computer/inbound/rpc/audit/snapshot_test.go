package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// answering is a log that answers every page with one.
type answering struct {
	Log
	page  audit.Page
	asked [3]string
	calls int
}

func (a *answering) Snapshot(_ context.Context, writer, known, cursor string) (*audit.Page, error) {
	a.asked, a.calls = [3]string{writer, known, cursor}, a.calls+1
	return &a.page, nil
}

func (a *answering) methods(t *testing.T) map[string]envelope.Method {
	return methods(bound(t, New(a, true), computerv1connect.AuditServiceSnapshotProcedure), peer{})
}

// The bytes of an answer are those the desktop has always read.
func TestAPageIsSpelledAsTheWireSpellsIt(t *testing.T) {
	next, since := "r:1", "old"
	for want, page := range map[string]audit.Page{
		`{"revision":"r","names":"n","unchanged":false,"since":"old","entries":[[0,2],{"b":"<é&>","a":1e2,"n":null}],"next":"r:1","diagnostics":{"droppedEntries":2},"corruptLines":4294967295,"readIncomplete":true}`: {
			Revision:   "r",
			Names:      "n",
			Since:      since,
			Next:       next,
			Entries:    [][]byte{[]byte(`[0,2]`), []byte(`{"b":"<é&>","a":1e2,"n":null}`)},
			Counters:   []byte(`{"droppedEntries":2}`),
			Corrupt:    4294967295,
			Incomplete: true,
		},
		`{"revision":"r","names":"n","unchanged":true,"entries":[],"corruptLines":0,"readIncomplete":false}`: {
			Revision:  "r",
			Names:     "n",
			Unchanged: true,
			Counters:  []byte{},
		},
	} {
		log := &answering{page: page}
		out, err := log.methods(t)["operation.log.snapshot"].Handle(t.Context(), envelope.Request{Body: []byte(`{"writer":"w","known":"k","cursor":"c"}`)})
		if err != nil || out.Status != "ok" || log.asked != [3]string{"w", "k", "c"} {
			t.Fatal(out, err, log.asked)
		}
		response := wire.OperationLogSnapshotResponse{
			Revision:       page.Revision,
			Names:          page.Names,
			Unchanged:      page.Unchanged,
			CorruptLines:   uint32(page.Corrupt),
			ReadIncomplete: page.Incomplete,
			Diagnostics:    page.Counters,
			Entries:        []byte("[" + string(bytes.Join(page.Entries, []byte(","))) + "]"),
		}
		if page.Since != "" {
			response.Since, response.Next = &since, &next
		}
		var plain bytes.Buffer
		if json.Compact(&plain, []byte(want)) != nil || text(response) != string(out.Data) {
			t.Fatalf("got  %s\nwant %s", out.Data, text(response))
		}
		plain.Reset()
		json.HTMLEscape(&plain, []byte(want))
		if plain.String() != string(out.Data) {
			t.Fatalf("got  %s\nwant %s", out.Data, plain.String())
		}
	}
}

func TestAReaderThatLeftReachesNoLog(t *testing.T) {
	gone, leave := context.WithCancel(t.Context())
	leave()
	log := &answering{}
	out, err := log.methods(t)["operation.log.snapshot"].Handle(gone, envelope.Request{Body: []byte(`{"writer":"w"}`)})
	if out != nil || !errors.Is(err, context.Canceled) || log.calls != 0 {
		t.Fatal(out, err, log.calls)
	}
}
