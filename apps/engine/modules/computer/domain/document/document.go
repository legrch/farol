// Package document is the owner's settings document, config.json, as a value:
// read, checked and written exactly as the desktop has always done it, so that
// the same document is the same bytes. A value is nil, bool, float64, string,
// []any or *Object. It holds no rule about what a change means.
package document

import (
	"regexp"
	"strconv"
	"time"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// Parse checks a value against the schema of config.json and answers it in the
// saved order with every default filled in.
func Parse(value any) (*Object, error) {
	out, _, ok := settings(value, true)
	if !ok {
		return nil, domain.ErrDocumentShape
	}
	return retired(out.(*Object)), nil
}

// Read reads the file's text.
func Read(raw []byte) (*Object, error) {
	value, err := Decode(raw)
	if err != nil {
		return nil, err
	}
	return Parse(value)
}

// File is the bytes config.json holds for a document.
func File(document *Object) []byte {
	return append(Indented(document), '\n')
}

func readiness(needsAction string) *Object {
	return New(
		Pair{"visited", false}, Pair{"skipped", false}, Pair{"configured", false}, Pair{"reachable", "unknown"},
		Pair{"verified", nil}, Pair{"needsAction", needsAction}, Pair{"unavailable", nil}, Pair{"outcomeUnknown", false},
	)
}

func emptyHosts() any {
	return New(Pair{"generation", 1.0}, Pair{"codex", nil}, Pair{"taskRoute", nil})
}

func emptyConnector() *Object {
	return New(
		Pair{"generation", 1.0}, Pair{"profile", "farol"}, Pair{"tunnelId", nil}, Pair{"tunnelClient", nil},
		Pair{"credential", "missing"}, Pair{"runtime", nil}, Pair{"confirmed", nil},
	)
}

func firstStep() any {
	return New(Pair{"currentStep", "chatgpt"}, Pair{"dismissed", false})
}

// Default is the document of a first run.
func Default(computerID string) (*Object, error) {
	return Parse(New(
		Pair{"schema", 1.0},
		Pair{"revision", 1.0},
		Pair{"general", New(Pair{"openAtLaunch", "home"}, Pair{"sidebarDefault", "full"}, Pair{"activityDetail", "summary"})},
		Pair{"computer", New(
			Pair{"computerId", computerID}, Pair{"generation", 1.0}, Pair{"name", "This Mac"}, Pair{"commands", "none"},
			Pair{"workspaces", []any{}}, Pair{"pendingEdit", nil},
		)},
		Pair{"nativeHosts", New(Pair{"generation", 1.0}, Pair{"codex", nil})},
		Pair{"connectors", New(Pair{"secureMcp", emptyConnector()})},
		Pair{"setup", New(
			Pair{"journey", firstStep()},
			Pair{"chatgpt", readiness("Sign in to the isolated Farol browser.")},
			Pair{"computer", readiness("Add a read-only workspace.")},
			Pair{"connect", readiness("Configure the Farol-only Computer connection.").Without("verified")},
			Pair{"hosts", readiness("Review one scoped native host integration.")},
			Pair{"verify", readiness("Run each configured capability check.")},
		)},
	))
}

var (
	identifier = text(uuid.V4)
	digest     = text(hexdigest.Valid)
	version    = matching(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?$`)
	decimal    = matching(`^[0-9]{1,20}$`)
	absolute   = text(canonicalPath)
	timestamp  = text(CanonicalTime)
)

var instant = regexp.MustCompile(`^(\d{4}|[+-]\d{6})-(\d\d)-(\d\d)T(\d\d):(\d\d):(\d\d)\.(\d{3})Z$`)

// The milliseconds a JavaScript Date holds either side of 1970.
const dateRange = 8_640_000_000_000_000

// CanonicalTime is a time written exactly as toISOString writes it.
func CanonicalTime(value string) bool {
	parts := instant.FindStringSubmatch(value)
	if parts == nil {
		return false
	}
	var n [7]int
	for i := range n {
		n[i], _ = strconv.Atoi(parts[i+1])
	}
	year, month, day := n[0], n[1], n[2]
	if len(parts[1]) > 4 && (year >= 0 && year <= 9999 || parts[1] == "-000000") {
		return false
	}
	days := [...]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	if month < 1 || month > 12 || day < 1 {
		return false
	}
	limit := days[month-1]
	if month == 2 && year%4 == 0 && (year%100 != 0 || year%400 == 0) {
		limit++
	}
	if day > limit || n[3] >= 24 || n[4] >= 60 || n[5] >= 60 {
		return false
	}
	at := time.Date(year, time.Month(month), day, n[3], n[4], n[5], 0, time.UTC).Unix()*1000 + int64(n[6])
	return at >= -dateRange && at <= dateRange
}

var generalFields = []field{
	{"openAtLaunch", oneOf("home", "browser", "computer", "activity", "settings")},
	{"sidebarDefault", oneOf("full", "rail")},
	{"activityDetail", oneOf("summary", "technical")},
}

var witness = nullable(strict(nil,
	field{"profile", sized(1, 160)}, field{"configRevision", positive()}, field{"workspaceId", nullable(identifier)},
	field{"runtimeGeneration", sized(1, 160)}, field{"buildId", digest}, field{"protocol", sized(1, 160)},
	field{"verifiedAt", timestamp}))

func readinessStep(verified check, extra ...field) check {
	return strict(nil, append([]field{
		field{"visited", boolean()},
		field{"skipped", boolean()},
		field{"configured", boolean()},
		field{"reachable", oneOf("unknown", "reachable", "unreachable")},
		field{"verified", verified},
		field{"needsAction", nullable(sized(1, 240))},
		field{"unavailable", nullable(sized(1, 240))},
		field{"outcomeUnknown", boolean()},
		field{"recovery", optional(exactly("rejoin_agent"))},
	}, extra...)...)
}

var step = readinessStep(witness)

var stepID = oneOf("chatgpt", "computer", "connect", "hosts", "verify")

var settings = strict(nil,
	field{"schema", exactly(1.0)},
	field{"revision", positive()},
	field{"general", strict(nil, generalFields...)},
	// The model policy is checked where it is resolved, so that a malformed one
	// cannot disable Computer.
	field{"tasks", anything},
	field{"computer", computer},
	field{"nativeHosts", otherwise(emptyHosts, strict(nil,
		field{"generation", positive()},
		field{"codex", nullable(codex)},
		field{"taskRoute", otherwise(null, nullable(taskRoute))},
	))},
	field{"connectors", otherwise(func() any { return New(Pair{"secureMcp", emptyConnector()}) },
		strict(nil, field{"secureMcp", connector}, field{"claude", optional(claudeGrant)}))},
	field{"setup", strict(nil,
		field{"journey", otherwise(firstStep, strict(nil, field{"currentStep", stepID}, field{"dismissed", boolean()}))},
		field{"chatgpt", readinessStep(witness, field{"observedAt", optional(timestamp)})},
		field{"computer", step},
		// An older file holds a verification here too; see retired.
		field{"connect", readinessStep(optional(witness))},
		field{"hosts", step},
		field{"verify", step},
	)},
)
