package process

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The limits of one prepare. They hold here whatever the engine checked before.
const (
	watchdogArguments      = wrappedArguments
	watchdogArgumentBytes  = wrappedTextBytes
	watchdogVariables      = 64
	watchdogVariableBytes  = 64 * 1024
	watchdogStdinBytes     = 1024 * 1024
	watchdogLifetimeMillis = int64(authority.ProcessExecutionLifetime / time.Millisecond)
	fullPrepare            = "prepare-full"
	openPrepare            = "prepare-full-open"
)

var watchdogVariableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// watchdogOrder is one checked prepare: everything the watchdog runs.
type watchdogOrder struct {
	interactive bool
	full        bool
	id          string
	executable  string
	cwd         string
	arguments   []string
	variables   map[string]string
	stdin       []byte
	deadline    time.Time
}

// watchdogFields are the top-level fields of one strict JSON object, nil for
// anything else.
func watchdogFields(raw []byte) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	if !validWatchdogJSON(raw) || json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	return fields
}

func watchdogExact(fields map[string]json.RawMessage, names ...string) bool {
	if len(fields) != len(names) {
		return false
	}
	for _, name := range names {
		if value, ok := fields[name]; !ok || string(value) == "null" {
			return false
		}
	}
	return true
}

func isWatchdogPrepare(fields map[string]json.RawMessage) bool {
	return string(fields["type"]) == `"prepare"` || string(fields["type"]) == `"prepare-full"` || string(fields["type"]) == `"prepare-full-open"`
}

// parseWatchdogControl accepts exactly {type, id}; the caller compares both.
func parseWatchdogControl(raw []byte) (watchdogControl, bool) {
	var control watchdogControl
	if !watchdogExact(watchdogFields(raw), "type", "id") || json.Unmarshal(raw, &control) != nil {
		return watchdogControl{}, false
	}
	return control, true
}

// parseWatchdogPrepare checks every field of one prepare at the given time.
func parseWatchdogPrepare(raw []byte, now time.Time) (watchdogOrder, bool) {
	// Pointers tell a null, which is refused, from an empty string.
	var message struct {
		ID          string             `json:"id"`
		Executable  string             `json:"executable"`
		Args        []*string          `json:"args"`
		Cwd         string             `json:"cwd"`
		Environment map[string]*string `json:"environment"`
		Stdin       string             `json:"stdinBase64"`
		Deadline    int64              `json:"deadlineAt"`
	}
	fields := watchdogFields(raw)
	interactive := string(fields["type"]) == `"prepare-full-open"`
	full := interactive || string(fields["type"]) == `"prepare-full"`
	budget, variables, limit := watchdogLifetimeMillis, watchdogVariables, watchdogVariableBytes
	if full {
		budget, variables, limit = authority.FullExecutionLifetime.Milliseconds(), fullVariables, fullVariableBytes
	}
	if !isWatchdogPrepare(fields) ||
		!watchdogExact(fields, "type", "id", "executable", "args", "cwd", "environment", "stdinBase64", "deadlineAt") ||
		json.Unmarshal(raw, &message) != nil || !digest.Valid(message.ID) ||
		!watchdogPath(message.Executable) || !watchdogPath(message.Cwd) ||
		len(message.Args) > watchdogArguments || len(message.Environment) > variables ||
		len(message.Stdin) > base64.StdEncoding.EncodedLen(watchdogStdinBytes) ||
		message.Deadline <= now.UnixMilli() || message.Deadline > now.UnixMilli()+budget {
		return watchdogOrder{}, false
	}
	order := watchdogOrder{
		interactive: interactive,
		full:        full,
		id:          message.ID,
		executable:  message.Executable,
		cwd:         message.Cwd,
		variables:   map[string]string{},
		deadline:    time.UnixMilli(message.Deadline),
	}
	size := 0
	for _, argument := range message.Args {
		if argument == nil || strings.ContainsRune(*argument, 0) {
			return watchdogOrder{}, false
		}
		size += len(*argument)
		order.arguments = append(order.arguments, *argument)
	}
	if size > watchdogArgumentBytes || full && (len(order.arguments) != 3 || order.arguments[0] != "-l" || order.arguments[1] != "-c") {
		return watchdogOrder{}, false
	}
	size = 0
	for name, value := range message.Environment {
		if value == nil || !watchdogVariableName.MatchString(name) || strings.ContainsRune(*value, 0) {
			return watchdogOrder{}, false
		}
		size += len(name) + len(*value) + 1
		order.variables[name] = *value
	}
	if size > limit {
		return watchdogOrder{}, false
	}
	stdin, err := base64.StdEncoding.Strict().DecodeString(message.Stdin)
	// The decoder skips line breaks, which the exact text does not have.
	if err != nil || interactive && len(stdin) > 0 || len(stdin) > watchdogStdinBytes || base64.StdEncoding.EncodeToString(stdin) != message.Stdin {
		return watchdogOrder{}, false
	}
	order.stdin = stdin
	return order, true
}

func watchdogPath(path string) bool {
	return strings.HasPrefix(path, "/") && !strings.ContainsRune(path, 0)
}
