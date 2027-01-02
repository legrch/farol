package operation

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/pkg/clock"
)

// The schema of the file is apps/desktop/chatgpt/record.ts: strict objects,
// keys in schema order. The domain judges the values; this file holds only what
// a value cannot say: the shape of the document, the spelling of a time and an
// empty string where the domain reads it as none.

var errRecord = errors.New("no journal can hold this record")

// encode spells a record as JSON.stringify(record, null, 2) and a newline. Every
// string of a valid record is ASCII that JSON leaves as it is.
func encode(r operation.Record) ([]byte, error) {
	created, createdOK := clock.Stamp(r.Created)
	updated, updatedOK := clock.Stamp(r.Updated)
	if !r.Valid() || !createdOK || !updatedOK {
		return nil, errRecord
	}
	var out bytes.Buffer
	out.WriteString("{\n  \"schema\": 1,\n  \"operationId\": " + quoted(r.ID) +
		",\n  \"kind\": " + quoted(string(r.Kind)) + ",\n  \"phase\": " + quoted(string(r.Phase)) +
		",\n  \"createdAt\": " + quoted(created) + ",\n  \"updatedAt\": " + quoted(updated) + ",\n  \"result\": ")
	if !r.HasResult {
		out.WriteString("null")
	} else {
		result := r.Result
		out.WriteString("{\n    \"state\": " + quoted(string(result.State)) +
			",\n    \"code\": " + nullable(result.Code) +
			",\n    \"deltaCount\": " + strconv.FormatInt(result.Deltas, 10) +
			",\n    \"observedCharacters\": " + strconv.FormatInt(result.Characters, 10) +
			",\n    \"attachmentCount\": " + strconv.FormatInt(result.Attachments, 10) +
			",\n    \"totalBytes\": " + strconv.FormatInt(result.Bytes, 10) +
			",\n    \"stagingCleanup\": " + nullable(string(result.Cleanup)) + "\n  }")
	}
	out.WriteString("\n}\n")
	return out.Bytes(), nil
}

func quoted(value string) string {
	return `"` + value + `"`
}

func nullable(value string) string {
	if value == "" {
		return "null"
	}
	return quoted(value)
}

// decode accepts exactly what the schema in record.ts accepts. Like JSON.parse,
// the standard library takes the last of two equal keys and reads bytes that are
// not UTF-8 as U+FFFD, which no value of the schema holds.
func decode(data []byte) (operation.Record, error) {
	if !json.Valid(data) {
		return operation.Record{}, repoport.ErrOperationCorrupt
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return operation.Record{}, errors.Join(repoport.ErrOperationCorrupt, err)
	}
	var r reader
	root := r.object(value, "schema", "operationId", "kind", "phase", "createdAt", "updatedAt", "result")
	record := operation.Record{
		ID:      r.text(root["operationId"]),
		Kind:    operation.Kind(r.text(root["kind"])),
		Phase:   operation.Phase(r.text(root["phase"])),
		Created: r.time(root["createdAt"]),
		Updated: r.time(root["updatedAt"]),
	}
	if result := root["result"]; result != nil {
		o := r.object(result, "state", "code", "deltaCount", "observedCharacters", "attachmentCount", "totalBytes", "stagingCleanup")
		record.HasResult = true
		record.Result = operation.Result{
			State:       operation.State(r.text(o["state"])),
			Code:        r.nullable(o["code"]),
			Deltas:      r.integer(o["deltaCount"]),
			Characters:  r.integer(o["observedCharacters"]),
			Attachments: r.integer(o["attachmentCount"]),
			Bytes:       r.integer(o["totalBytes"]),
			Cleanup:     operation.Cleanup(r.nullable(o["stagingCleanup"])),
		}
	}
	if r.integer(root["schema"]) != 1 || r.bad || !record.Valid() {
		return operation.Record{}, repoport.ErrOperationCorrupt
	}
	return record, nil
}

// reader takes values out of a parsed document and remembers any that did not
// have the schema's shape.
type reader struct {
	bad bool
}

// object takes a strict object: every key, and no other.
func (r *reader) object(value any, keys ...string) map[string]any {
	members, ok := value.(map[string]any)
	for _, key := range keys {
		_, found := members[key]
		ok = ok && found
	}
	r.bad = r.bad || !ok || len(members) != len(keys)
	return members
}

func (r *reader) text(value any) string {
	text, ok := value.(string)
	r.bad = r.bad || !ok
	return text
}

// nullable takes null or a string that stands for something.
func (r *reader) nullable(value any) string {
	if value == nil {
		return ""
	}
	text := r.text(value)
	r.bad = r.bad || text == ""
	return text
}

// integer judges a number by its value, as JavaScript does: 1.0, 3e1 and -0 are
// integers. One past the safe integers is refused.
func (r *reader) integer(value any) int64 {
	text, ok := value.(json.Number)
	n, err := strconv.ParseFloat(string(text), 64)
	if !ok || err != nil || n != math.Trunc(n) || n < 0 || n > operation.MaxInteger {
		r.bad = true
		return 0
	}
	return int64(n)
}

// time takes only the spelling of Date.prototype.toISOString.
func (r *reader) time(value any) (at time.Time) {
	at, ok := clock.Unstamp(r.text(value))
	r.bad = r.bad || !ok
	return at
}
