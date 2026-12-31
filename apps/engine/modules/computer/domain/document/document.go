// Package document is the owner's settings document, config.json, as a value:
// read, checked and written exactly as the desktop has always done it, so that
// the same document is the same bytes. A value is nil, bool, float64, string,
// []any or *Object. It holds no rule about what a change means.
package document

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
)

// Parse checks a value against the schema of config.json and answers it in the
// saved order with every default filled in.
func Parse(value any) (*Object, error) {
	out, _, ok := settings(value, true)
	if !ok {
		return nil, ErrShape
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

// canonicalPath is an absolute path with no empty, dot or parent component.
func canonicalPath(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.ContainsRune(path, 0) {
		return false
	}
	if path == "/" {
		return true
	}
	for part := range strings.SplitSeq(path[1:], "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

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

// journalTime is zod's datetime: UTC, seconds required, any fraction.
var journalTime = matching(`^(?:(?:\d\d[2468][048]|\d\d[13579][26]|\d\d0[48]|[02468][048]00|[13579][26]00)-02-29|\d{4}-(?:(?:0[13578]|1[02])-(?:0[1-9]|[12]\d|3[01])|(?:0[469]|11)-(?:0[1-9]|[12]\d|30)|(?:02)-(?:0[1-9]|1\d|2[0-8])))T(?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d+)?Z$`)

// relative is a path below a workspace.
func relative(value string) bool {
	if value == "" || Units(value) > 4096 || strings.HasPrefix(value, "/") || strings.HasSuffix(value, "/") ||
		strings.Contains(value, `\`) {
		return false
	}
	for part := range strings.SplitSeq(value, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
		for i := range len(part) {
			if part[i] < 32 || part[i] == 127 {
				return false
			}
		}
	}
	return true
}

var rootIdentity = strict(nil, field{"device", decimal}, field{"inode", decimal})

// bounded is a canonical unsigned decimal no larger than maximum.
func bounded(maximum uint64, zero bool) check {
	shape := regexp.MustCompile(`^(?:0|[1-9][0-9]*)$`)
	return text(func(value string) bool {
		number, err := strconv.ParseUint(value, 10, 64)
		return err == nil && shape.MatchString(value) && number <= maximum && (zero || value != "0")
	})
}

var continuity = strict(nil,
	field{"schema", exactly("farol.workspace-continuity/1")},
	field{"computerId", identifier},
	field{"workspaceId", identifier},
	field{"root", absolute},
	field{"filesystem", exactly("apfs")},
	field{"volumeUuid", text(func(value string) bool {
		return volume.MatchString(value) && value != "00000000-0000-0000-0000-000000000000"
	})},
	field{"fileId", bounded(1<<64-1, false)},
	field{"birthSeconds", bounded(1<<63-1, true)},
	field{"birthNanoseconds", bounded(999_999_999, true)},
	field{"enrollment", strict(nil, field{"operationId", identifier}, field{"selectedAt", timestamp}, field{"policySha256", digest})},
)

var volume = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var accessCheck = strict(nil,
	field{"checkId", optional(identifier)},
	field{"buildId", digest},
	field{"computerGeneration", positive()},
	field{"verifiedAt", timestamp},
	field{"rootIdentity", rootIdentity},
	field{"writableByOthers", optional(exactly(true))},
)

var workspace = strict(approvedWorkspace,
	field{"workspaceId", identifier},
	field{"root", absolute},
	field{"label", trimmed(1, 120)},
	field{"access", oneOf("read", "write")},
	field{"excludedPaths", array(32, absolute)},
	field{"rootIdentity", optional(rootIdentity)},
	field{"continuity", optional(continuity)},
	field{"gitMetadata", optional(strict(nil, field{"gitDirectory", absolute}, field{"commonDirectory", absolute}))},
	field{"gitHistoryApproved", optional(boolean())},
	field{"accessCheck", optional(nullable(accessCheck))},
)

// approvedWorkspace binds continuity to the folder and keeps every exclusion
// strictly below the root.
func approvedWorkspace(w *Object) bool {
	root := w.Text("root")
	if c := w.At("continuity"); c != nil {
		if c.Text("workspaceId") != w.Text("workspaceId") || c.Text("root") != root ||
			w.At("rootIdentity") == nil || c.Text("fileId") != w.Text("rootIdentity.inode") {
			return false
		}
	}
	below := root + "/"
	if root == "/" {
		below = "/"
	}
	seen := map[any]bool{}
	for _, excluded := range w.List("excludedPaths") {
		path, _ := excluded.(string)
		if seen[path] || path == root || !strings.HasPrefix(path, below) {
			return false
		}
		seen[path] = true
	}
	return true
}

func journal(more ...field) check {
	return strict(nil, append([]field{
		{"operationId", identifier},
		{"workspaceId", identifier},
		{"relativePath", text(relative)},
		{"computerGeneration", positive()},
		{"submittedAt", journalTime},
	}, more...)...)
}

// pendingEdit reads the two journal shapes of one undelivered guarded edit.
var pendingEdit = either(
	journal(),
	journal(field{"backend", exactly("go-owner-v2")}, field{"profileId", identifier}, field{"beforeSha256", digest}),
)

var computer = strict(func(c *Object) bool {
	for _, member := range c.List("workspaces") {
		if w, _ := member.(*Object); w.At("continuity") != nil && w.Text("continuity.computerId") != c.Text("computerId") {
			return false
		}
	}
	return true
},
	field{"computerId", identifier},
	field{"generation", positive()},
	field{"name", trimmed(1, 80)},
	field{"commandGeneration", optional(either(exactly(0.0), positive()))},
	field{"commands", otherwise(func() any { return "none" }, commandsChoice)},
	field{"filePolicy", optional(oneOf("", "approved-roots-v1"))},
	field{"workspaces", array(64, workspace)},
	field{"pendingEdit", otherwise(null, nullable(pendingEdit))},
)

func binding(more ...field) check {
	return strict(nil, append([]field{
		{"executablePath", absolute},
		{"executableSha256", digest},
		{"baseSchemaSha256", digest},
	}, more...)...)
}

var unavailable = binding(
	field{"status", exactly("unavailable")},
	field{"code", oneOf(
		"CODEX_HOST_SCHEMA_UNSAFE", "CODEX_HOST_SCHEMA_INVALID", "CODEX_HOST_HANDOFF_UNAVAILABLE",
		"CODEX_HOST_FOLLOWUP_UNAVAILABLE", "CODEX_HOST_TASK_SOURCE_CHANGED", "CODEX_HOST_TASK_SOURCE_UNCONFIRMED",
	)},
)

var taskEvidence = strict(consistentSource,
	field{"handoff", either(unavailable, binding(
		field{"status", exactly("supported")},
		field{"contract", strict(nil,
			field{"version", version}, field{"protocol", exactly("codex-app-server/v2")},
			field{"schemaSha256", digest}, field{"projectBoundCreateStatus", exactly(true)})},
	))},
	field{"followup", either(unavailable, binding(
		field{"status", exactly("supported")},
		field{"contract", strict(nil,
			field{"kind", exactly("codex-followup-schema/v1")}, field{"protocol", exactly("codex-app-server/v2")},
			field{"baseSchemaSha256", digest}, field{"schemaSha256", digest})},
	))},
)

func consistentSource(source *Object) bool {
	handoff, followup := source.At("handoff"), source.At("followup")
	changed := func(w *Object) bool {
		return w.Text("status") == "unavailable" && w.Text("code") == "CODEX_HOST_TASK_SOURCE_CHANGED"
	}
	if changed(handoff) != changed(followup) {
		return false
	}
	for _, key := range []string{"executablePath", "executableSha256", "baseSchemaSha256"} {
		if handoff.Text(key) != followup.Text(key) {
			return false
		}
	}
	supported := handoff.Text("status") == "supported"
	if supported && handoff.Text("contract.schemaSha256") == handoff.Text("baseSchemaSha256") {
		return false
	}
	if followup.Text("status") != "supported" {
		return true
	}
	return supported &&
		followup.Text("contract.baseSchemaSha256") == handoff.Text("contract.schemaSha256") &&
		followup.Text("contract.schemaSha256") != handoff.Text("contract.schemaSha256") &&
		followup.Text("contract.schemaSha256") != handoff.Text("baseSchemaSha256")
}

var generalFields = []field{
	{"openAtLaunch", oneOf("home", "browser", "computer", "activity", "settings")},
	{"sidebarDefault", oneOf("full", "rail")},
	{"activityDetail", oneOf("summary", "technical")},
}

// agentFields are what a check of a native agent reports.
var agentFields = []field{
	{"model", exactly("gpt-6-astra")}, {"executableSha256", digest}, {"schemaSha256", digest},
	{"buildId", digest}, {"workspaceId", identifier}, {"computerGeneration", positive()},
	{"transport", exactly("codex-native-agent/spawn-prompt-sha256-v1")},
	{"authorityRole", oneOf("agent", "critic")}, {"hostRole", nullable(sized(1, 160))},
	{"delegationDigest", digest}, {"parentThreadSha256", digest}, {"childThreadSha256", digest},
	{"boundedRunning", exactly(true)}, {"modelTurnsSubmitted", exactly(1.0)},
	{"fallbackAllowed", exactly(false)}, {"descendantCount", exactly(0.0)},
	{"resultRefProtocol", exactly("codex-app-server")}, {"resultRetention", exactly("durable")},
	{"parentDelivery", exactly("acknowledged")},
	{"workspaceEnforcement", oneOf("not_verified", "verified")},
}

var localVerification = strict(nil,
	field{"executableSha256", digest}, field{"schemaSha256", digest},
	field{"buildId", digest}, field{"verifiedAt", timestamp},
)

var codex = strict(nil,
	field{"executablePath", absolute},
	field{"executableSha256", digest},
	field{"version", version},
	field{"protocol", exactly("codex-app-server/v2")},
	field{"schemaSha256", digest},
	field{"verifiedAt", timestamp},
	field{"localVerification", otherwise(null, nullable(localVerification))},
	field{"taskSource", otherwise(null, nullable(strict(nil,
		field{"hostGeneration", positive()},
		field{"localVerification", localVerification},
		field{"evidence", taskEvidence},
	)))},
	field{"liveVerification", otherwise(null, nullable(strict(nil,
		field{"model", exactly("gpt-6-astra")}, field{"executableSha256", digest}, field{"schemaSha256", digest},
		field{"buildId", digest}, field{"dynamicTool", exactly("farol_ping")}, field{"verifiedAt", timestamp},
	)))},
	field{"agentVerification", otherwise(null, nullable(strict(nil,
		append(slices.Clone(agentFields), field{"verifiedAt", timestamp})...)))},
)

var taskRoute = strict(func(route *Object) bool {
	return route.Get("observeTurnId") == nil || route.Get("observeThreadId") != nil
},
	field{"transport", exactly("codex-shared-proxy/v1")},
	field{"socketPath", absolute},
	field{"expectedCodexHome", absolute},
	field{"workspaceId", identifier},
	field{"projectId", identifier},
	field{"observeThreadId", optional(matching(`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`))},
	field{"observeTurnId", optional(matching(`^[A-Za-z0-9_-]{1,120}$`))},
	field{"projectRoot", absolute},
	field{"projectIdentity", rootIdentity},
	field{"writerIdentity", optional(rootIdentity)},
	field{"gitCommonDirectory", absolute},
	field{"execution", strict(nil,
		field{"sandbox", oneOf("read-only", "workspace-write")},
		field{"approvalPolicy", oneOf("untrusted", "on-request")})},
	field{"harness", exactly("codex")},
	field{"computerGeneration", positive()},
	field{"hostGeneration", positive()},
	field{"approvedAt", timestamp},
	field{"expiresAt", positive()},
)

var tunnelID = matching(`^[0-9A-Za-z._:-]{1,160}$`)

// attachment, challenge and appVerificationPending are read from older files
// only; see retired.
var attachment = nullable(strict(nil,
	field{"tunnelId", sized(1, 160)},
	field{"workspaceId", nullable(identifier)},
	field{"connectorGeneration", positive()},
	field{"runtimeGeneration", digest},
	field{"computerGeneration", positive()},
	field{"buildId", digest},
	field{"challengeSha256", digest},
	field{"receiptSha256", digest},
	field{"verifiedAt", timestamp},
))

var connector = strict(nil,
	field{"generation", positive()},
	field{"profile", exactly("farol")},
	field{"tunnelId", nullable(tunnelID)},
	field{"tunnelClient", nullable(strict(nil,
		field{"executablePath", absolute}, field{"executableSha256", digest}, field{"version", version},
		field{"protocol", exactly("openai-tunnel-client/v1")}, field{"verifiedAt", timestamp}))},
	field{"credential", oneOf("missing", "stored")},
	field{"chatgptApp", optional(nullable(strict(nil,
		field{"name", matching(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$`)},
		field{"tunnelId", tunnelID}, field{"connectorGeneration", positive()})))},
	field{"runtime", nullable(strict(nil,
		field{"state", oneOf("ready", "unreachable", "outcome_unknown")}, field{"connectorGeneration", positive()},
		field{"runtimeGeneration", digest}, field{"computerGeneration", positive()},
		field{"buildId", digest}, field{"observedAt", timestamp}))},
	field{"confirmed", otherwise(null, nullable(strict(nil,
		field{"tunnelId", tunnelID}, field{"connectorGeneration", positive()}, field{"confirmedAt", timestamp})))},
	field{"appVerificationPending", optional(boolean())},
	field{"challenge", optional(nullable(strict(nil,
		field{"value", identifier}, field{"challengeSha256", digest}, field{"runtimeGeneration", digest},
		field{"computerGeneration", positive()}, field{"buildId", digest}, field{"preparedAt", timestamp})))},
	field{"attachment", optional(attachment)},
	field{"lastVerifiedAttachment", optional(attachment)},
)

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
		strict(nil, field{"secureMcp", connector}))},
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
