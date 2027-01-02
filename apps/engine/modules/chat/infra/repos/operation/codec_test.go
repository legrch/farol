package operation

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// The table states what every build reads and writes: the files, their verdicts
// and their spelling.
func TestDecodeAsTheSharedTableStates(t *testing.T) {
	data, err := os.ReadFile("../../../../../../../tests/fixtures/chatgpt-task-journal.json")
	must(t, err)
	var table struct {
		Reading []struct {
			Name      string
			Content   string
			Padding   int
			Canonical *string
		}
	}
	must(t, json.Unmarshal(data, &table))
	if len(table.Reading) < 50 {
		t.Fatal("the table lost its cases", len(table.Reading))
	}
	for _, c := range table.Reading {
		t.Run(c.Name, func(t *testing.T) {
			r, state := ledger(t)
			_, err := r.FindOperation(background)
			must(t, err)
			must(t, os.WriteFile(path(state), []byte(c.Content+strings.Repeat(" ", c.Padding)), 0o600))
			record, err := r.FindOperation(background)
			if c.Canonical == nil {
				if record != nil || !errors.Is(err, repoport.ErrOperationCorrupt) {
					t.Fatal("accepted", record, err)
				}
				return
			}
			must(t, err)
			if record == nil {
				t.Fatal("missing record")
			}
			if got := spelled(t, *record); got != *c.Canonical {
				t.Fatal(got)
			}
		})
	}
}

// Bytes that are not UTF-8 are read as JSON.parse reads them, and no value of
// the schema holds what they become.
func TestBytesThatAreNotTextAreCorrupt(t *testing.T) {
	text := spelled(t, in(operation.Prepared))
	for _, altered := range []string{
		strings.Replace(text, "readonly", "read\xffonly", 1),
		strings.Replace(text, `"kind"`, "\"k\xffnd\"", 1),
		"\xff" + text,
	} {
		if _, err := decode([]byte(altered)); !errors.Is(err, repoport.ErrOperationCorrupt) {
			t.Error(altered, err)
		}
	}
}

func TestEncodeRefusesWhatTheFileCannotHold(t *testing.T) {
	after := time.UnixMilli(8_640_000_000_000_001)
	for name, spoil := range map[string]func(*operation.Record){
		"no record": func(r *operation.Record) { *r = operation.Record{} },
		"a code with quotes": func(r *operation.Record) {
			r.HasResult, r.Result = true, operation.Result{
				State: operation.Completed,
				Code:  `A"`,
			}
		},
		"made after dates":  func(r *operation.Record) { r.Created = after },
		"saved after dates": func(r *operation.Record) { r.Updated = after },
	} {
		record := in(operation.Prepared)
		spoil(&record)
		if data, err := encode(record); data != nil || !errors.Is(err, errRecord) {
			t.Error(name, err)
		}
	}
}
