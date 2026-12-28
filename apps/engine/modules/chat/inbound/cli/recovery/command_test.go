package recovery

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func TestDecodeIsStrictAndCanonical(t *testing.T) {
	var value store.EmptyRecoveryInput
	if !decode([]byte(`{"OwnerID":"owner"}`), &value) || value.OwnerID != "owner" {
		t.Fatalf("canonical selection refused: %+v", value)
	}
	for _, raw := range []string{``, `{`, `{"ownerID":"owner"}`, `{"Other":1}`, `{"OwnerID":"a","OwnerID":"b"}`, `{} {}`, `[]`, `null`} {
		var v store.EmptyRecoveryInput
		if decode([]byte(raw), &v) {
			t.Errorf("decode(%s) accepted", raw)
		}
	}
	if !selected(store.EmptyRecoveryInput{}) || selected(store.EmptyRecoveryInput{Profile: recovery.RecoveryProfile{Root: "/p"}}) {
		t.Fatal("a selection must leave its profile to the flags")
	}
}

type shortWriter struct{ n int }

func (w shortWriter) Write(p []byte) (int, error) { return min(w.n, len(p)), nil }

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestLineWritesOneJSONLineOrFails(t *testing.T) {
	var out bytes.Buffer
	if err := line(&out, map[string]int{"a": 1}); err != nil || out.String() != "{\"a\":1}\n" {
		t.Fatalf("line = %q, %v", out.String(), err)
	}
	if err := line(shortWriter{3}, map[string]int{"a": 1}); err != io.ErrShortWrite {
		t.Fatal(err)
	}
	if err := line(failingWriter{}, map[string]int{"a": 1}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if err := line(&out, func() {}); err == nil {
		t.Fatal("unencodable value written")
	}
}

// digest is the JSON array encoding/json writes for a [32]byte.
func digest(d [32]byte) string {
	elements := make([]string, len(d))
	for i, b := range d {
		elements[i] = strconv.Itoa(int(b))
	}
	return "[" + strings.Join(elements, ",") + "]"
}

// malformedDigests are JSON arrays that are not exactly 32 bytes. Before the
// length check, encoding/json decoded the first four as d itself whenever its
// last byte is zero: excess elements are dropped, a missing one is zero and a
// null one is skipped.
func malformedDigests(d [32]byte) map[string]string {
	valid := strings.TrimSuffix(digest(d), "]")
	last := strings.LastIndex(valid, ",")
	return map[string]string{
		"excess 0":     valid + ",0]",
		"excess 255":   valid + ",255]",
		"truncated":    valid[:last] + "]",
		"null element": valid[:last] + ",null]",
		"256":          valid[:last] + ",256]",
		"negative":     valid[:last] + ",-1]",
	}
}

func TestMalformedDigestsAreNot32Bytes(t *testing.T) {
	for name, raw := range malformedDigests([32]byte{7}) {
		var elements []any
		if err := json.Unmarshal([]byte(raw), &elements); err != nil {
			t.Fatal(name, err)
		}
		if n := len(elements); name == "excess 0" || name == "excess 255" {
			if n != 33 {
				t.Fatal(name, n)
			}
		} else if name == "truncated" && n != 31 || name != "truncated" && n != 32 {
			t.Fatal(name, n)
		}
	}
}

// selectionDigests are the digest fields of an empty recovery selection.
var selectionDigests = []string{`{"AccessDigest":%s}`, `{"Selection":{"HeadDigest":%s}}`, `{"Selection":{"LifecycleDigest":%s}}`, `{"Interrupted":{"OriginalHandoffID":"h","ExpectedACKDigest":%s}}`}

// malformedSelections puts each malformed zero digest in each field template.
func malformedSelections(fields []string) map[string]string {
	selections := map[string]string{}
	for _, field := range fields {
		for name, malformed := range malformedDigests([32]byte{}) {
			raw := fmt.Sprintf(field, malformed)
			selections[name+" in "+raw] = raw
		}
	}
	return selections
}

// acknowledgementCases are host acknowledgement lines for prepared, each with
// the publication the host step returns and its error.
func acknowledgementCases(t *testing.T) map[string]struct {
	line string
	host handoff.Publication
	err  error
} {
	t.Helper()
	exact := ackLine(t, prepared)
	crossed := prepared
	crossed.HandoffID = "other"
	digestField := `"ReceiptDigest":` + digest(prepared.ReceiptDigest)
	if !strings.Contains(exact, digestField) || !strings.Contains(exact, `"HandoffID":"handoff",`) {
		t.Fatal("publication encoding changed")
	}
	unknown := handoff.Publication{}
	return map[string]struct {
		line string
		host handoff.Publication
		err  error
	}{
		"exact":         {exact, prepared, nil},
		"missing field": {strings.Replace(exact, `"HandoffID":"handoff",`, "", 1), unknown, handoff.Unknown},
		"short digest":  {strings.Replace(exact, digestField, `"ReceiptDigest":`+malformedDigests(prepared.ReceiptDigest)["truncated"], 1), unknown, handoff.Unknown},
		"unknown field": {strings.Replace(exact, `{"Publication"`, `{"Other":1,"Publication"`, 1), unknown, handoff.Unknown},
		"extra value":   {strings.TrimSuffix(exact, "\n") + " {}\n", unknown, handoff.Unknown},
		"over-length":   {`{"Publication":{"HandoffID":"` + strings.Repeat("x", 4096) + `"}}` + "\n", unknown, handoff.Unknown},
		"crossed":       {ackLine(t, crossed), crossed, nil},
	}
}

func TestAcknowledgeReadsOnlyAnExactCompleteLine(t *testing.T) {
	for name, c := range acknowledgementCases(t) {
		got, err := acknowledge(bufio.NewReader(strings.NewReader(c.line)))
		if got != c.host || err != c.err {
			t.Errorf("%s: acknowledge = %+v, %v", name, got, err)
		}
	}
	for name, raw := range map[string]string{"eof": "", "no newline": strings.TrimSuffix(ackLine(t, prepared), "\n"), "not json": "not json\n", "alias": strings.Replace(ackLine(t, prepared), `"Publication"`, `"publication"`, 1)} {
		if got, err := acknowledge(bufio.NewReader(strings.NewReader(raw))); got != (handoff.Publication{}) || err != handoff.Unknown {
			t.Errorf("%s: acknowledge = %+v, %v", name, got, err)
		}
	}
}

// One malformed acknowledgement set through both preparations: each keeps
// its own diagnostic and its own published line, and only the exact
// publication is acknowledged.
func TestBothPreparationsShareTheAcknowledgementOutcomes(t *testing.T) {
	for name, c := range acknowledgementCases(t) {
		wantCode, lines := 1, 1
		if name == "exact" {
			wantCode, lines = 0, 2
		}
		out := &stream{Buffer: &bytes.Buffer{}}
		code, diagnostics, host, err := run(t, "{}\n"+c.line, out, time.Now())
		wantDiagnostics := "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"
		if wantCode == 0 {
			wantDiagnostics = ""
		}
		if code != wantCode || diagnostics != wantDiagnostics || host != c.host || err != c.err || strings.Count(out.String(), "\n") != lines || !strings.HasPrefix(out.String(), `{"schema":"farol-empty-recovery-prepared/1"`) {
			t.Errorf("empty %s: exit %d, %q, host %+v, %v, output %q", name, code, diagnostics, host, err, out.String())
		}
		out = &stream{Buffer: &bytes.Buffer{}}
		r := runPreserved(t, prepared, "{}\n"+c.line, out)
		wantDiagnostics = "PRESERVED_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"
		if wantCode == 0 {
			wantDiagnostics = ""
		}
		if r.code != wantCode || r.diagnostics != wantDiagnostics || r.host != c.host || r.hostErr != c.err || strings.Count(out.String(), "\n") != lines || !strings.HasPrefix(out.String(), `{"schema":"farol-preserved-recovery-prepared/1"`) {
			t.Errorf("preserved %s: %+v, output %q", name, r, out.String())
		}
	}
}
