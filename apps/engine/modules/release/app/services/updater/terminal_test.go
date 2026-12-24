package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	executionapp "github.com/legrch/farol/apps/engine/modules/release/app/services/execution"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"strings"
	"testing"
)

const closedHelperExecID = "11111111111111111111111111111111"

func TestClosedHelperTerminalMapping(t *testing.T) {
	id := closedHelperExecID
	want := func(phase, code string, withID bool) string {
		s := `{"phase": "` + phase + `"`
		if code != "" {
			s += `, "error": "` + code + `"`
		}
		if withID {
			s += `, "operationId": "` + id + `"`
		}
		return s + "}\n"
	}
	failure := func(f executionapp.Failure) error { return &f }
	long := strings.Repeat("a", 81)
	cases := []struct {
		name   string
		id     string
		result *capability.UpdaterResult
		err    error
		line   string
		exit   int
	}{
		{"verified", id, &capability.UpdaterResult{Phase: "verified"}, nil, want("verified", "", true), 0},
		{"rolled-back", id, &capability.UpdaterResult{Phase: "rolled_back"}, nil, want("rolled_back", "", true), 0},
		{"result-code", id, &capability.UpdaterResult{Phase: "rolled_back", Code: "target_verification"}, nil, want("rolled_back", "target_verification", true), 70},
		{"failure-refusal", id, nil, failure(executionapp.Failure{Code: "closed_rollback_pair", Phase: "refused"}), want("refused", "closed_rollback_pair", true), 70},
		{"failure-with-clean-cause", id, nil, failure(executionapp.Failure{Code: "journal_invalid", Phase: "refused", Cause: context.Canceled}), want("refused", "journal_invalid", true), 70},
		{"failure-beats-result", id, &capability.UpdaterResult{Phase: "verified"}, failure(executionapp.Failure{Code: "x", Phase: "refused"}), want("refused", "x", true), 70},
		{"error-beats-clean-result", id, &capability.UpdaterResult{Phase: "verified"}, errors.New("late"), want("unknown", "internal", true), 79},
		{"uncertain", id, nil, failure(executionapp.Failure{Code: "x", Phase: "refused", Uncertain: true}), want("unknown", "internal", true), 79},
		{"internal", id, nil, failure(executionapp.Failure{Code: "x", Phase: "refused", Internal: true}), want("unknown", "internal", true), 79},
		{"digest-refusal-with-joined-native-cause", id, nil, &executionapp.Failure{Code: "digest", Phase: "refused", Cause: errors.Join(&release.HelperRecoveryFailure{Code: "digest", Phase: "refused"}, nil)}, want("refused", "digest", true), 70},
		{"non-failure", id, nil, errors.New("plain"), want("unknown", "internal", true), 79},
		{"wrapped-failure", id, nil, fmt.Errorf("w: %w", &executionapp.Failure{Code: "x", Phase: "refused"}), want("unknown", "internal", true), 79},
		{"scope-failure", id, nil, fail(true, &executionapp.Failure{Code: "x", Phase: "refused"}), want("unknown", "internal", true), 79},
		{"typed-nil-failure", id, nil, (*executionapp.Failure)(nil), want("unknown", "internal", true), 79},
		{"nil-nil", id, nil, nil, want("unknown", "internal", true), 79},
		{"empty-phase", id, &capability.UpdaterResult{}, nil, want("unknown", "internal", true), 79},
		{"bad-phase-uppercase", id, &capability.UpdaterResult{Phase: "Verified"}, nil, want("unknown", "internal", true), 79},
		{"bad-phase-digit", id, &capability.UpdaterResult{Phase: "phase2"}, nil, want("unknown", "internal", true), 79},
		{"bad-phase-quote", id, &capability.UpdaterResult{Phase: `a"b`}, nil, want("unknown", "internal", true), 79},
		{"bad-phase-length", id, &capability.UpdaterResult{Phase: strings.Repeat("a", 41)}, nil, want("unknown", "internal", true), 79},
		{"bad-code-leading-digit", id, &capability.UpdaterResult{Phase: "verified", Code: "1x"}, nil, want("unknown", "internal", true), 79},
		{"bad-code-char", id, &capability.UpdaterResult{Phase: "verified", Code: "a-b"}, nil, want("unknown", "internal", true), 79},
		{"bad-code-length", id, &capability.UpdaterResult{Phase: "verified", Code: long}, nil, want("unknown", "internal", true), 79},
		{"failure-bad-phase", id, nil, failure(executionapp.Failure{Code: "x", Phase: "Refused"}), want("unknown", "internal", true), 79},
		{"failure-empty-code", id, nil, failure(executionapp.Failure{Phase: "refused"}), want("unknown", "internal", true), 79},
		{"bad-id-short", "abc", &capability.UpdaterResult{Phase: "verified"}, nil, want("unknown", "internal", false), 79},
		{"bad-id-uppercase", strings.ToUpper(id[:31]) + "A", &capability.UpdaterResult{Phase: "verified"}, nil, want("unknown", "internal", false), 79},
		{"empty-id", "", nil, nil, want("unknown", "internal", false), 79},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			line, exit := terminalLine(c.id, c.result, c.err)
			if exit != c.exit || string(line) != c.line {
				t.Fatalf("got %d %q, want %d %q", exit, line, c.exit, c.line)
			}
			// Every line satisfies the desktop parser's contract.
			if len(line) > 4096 || !strings.HasSuffix(string(line), "\n") {
				t.Fatal("line size or terminator")
			}
			var record map[string]string
			if json.Unmarshal(line, &record) != nil {
				t.Fatal("not a flat JSON object of strings")
			}
			if !updaterdomain.Phase(record["phase"]) {
				t.Fatal("phase outside the parser's pattern")
			}
			if e, ok := record["error"]; ok && !updaterdomain.Code(e) {
				t.Fatal("error outside the parser's pattern")
			}
			if n := len(record); n != 2 && n != 3 && c.id != "" && updaterdomain.ID(c.id) {
				t.Fatal("key count outside 2 or 3", n)
			}
			if updaterdomain.ID(c.id) && record["operationId"] != c.id {
				t.Fatal("operation id not echoed")
			}
		})
	}
	// Key order is phase, error, operationId, exactly as Python's dict.
	line, _ := terminalLine(id, nil, failure(executionapp.Failure{Code: "c", Phase: "p"}))
	p, e, o := bytes.Index(line, []byte(`"phase"`)), bytes.Index(line, []byte(`"error"`)), bytes.Index(line, []byte(`"operationId"`))
	if !(0 < p+1 && p < e && e < o) {
		t.Fatal("key order", string(line))
	}
}

// A refusal whose frame was already sent reports its own operation ID, phase
// and code with exit 70, whatever ID the entry learned; a malformed one is
// unknown and names the learned ID only when that is well formed.
func TestClosedHelperTerminalMapsASentRefusal(t *testing.T) {
	id, other := closedHelperExecID, strings.Repeat("2", 32)
	unknown := func(withID bool) string {
		if withID {
			return `{"phase": "unknown", "error": "internal", "operationId": "` + id + `"}` + "\n"
		}
		return `{"phase": "unknown", "error": "internal"}` + "\n"
	}
	var typedNil *refused
	for _, tc := range []struct {
		name    string
		learned string
		err     error
		line    string
		exit    int
	}{
		{"sent", id, &refused{operationID: id, phase: "refused", code: "digest"}, `{"phase": "refused", "error": "digest", "operationId": "` + id + `"}` + "\n", 70},
		{"sent-before-the-id-was-learned", "", &refused{operationID: other, phase: "prepared", code: "staged_changed"}, `{"phase": "prepared", "error": "staged_changed", "operationId": "` + other + `"}` + "\n", 70},
		{"sent-names-its-own-id", id, &refused{operationID: other, phase: "refused", code: "digest"}, `{"phase": "refused", "error": "digest", "operationId": "` + other + `"}` + "\n", 70},
		{"bad-id", id, &refused{operationID: "abc", phase: "refused", code: "digest"}, unknown(true), 79},
		{"bad-id-unlearned", "", &refused{operationID: "abc", phase: "refused", code: "digest"}, unknown(false), 79},
		{"bad-phase", id, &refused{operationID: id, phase: "Refused", code: "digest"}, unknown(true), 79},
		{"bad-code", id, &refused{operationID: id, phase: "refused", code: "Digest"}, unknown(true), 79},
		{"typed-nil", id, typedNil, unknown(true), 79},
		{"wrapped", id, fail(true, &refused{operationID: id, phase: "refused", code: "digest"}), unknown(true), 79},
		{"record-is-not-sent", id, &refusalRecord{phase: "refused", code: "digest"}, unknown(true), 79},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line, exit := terminalLine(tc.learned, &capability.UpdaterResult{Phase: "verified"}, tc.err)
			if exit != tc.exit || string(line) != tc.line {
				t.Fatalf("got %d %q, want %d %q", exit, line, tc.exit, tc.line)
			}
		})
	}
}
