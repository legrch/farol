package source

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ResolveQuery is one immutable saved snapshot and the caller's sampled clock.
type ResolveQuery struct {
	Settings    []byte
	NowMillis   int64
	JournalOnly bool
}

type ResolveResult struct {
	Status string
	Source *CodexSource
	Read   *ReadReference
}

// Resolve consumes one immutable caller snapshot and explicit sampled clock.
// Saved metadata is not a physical recheck, publication or Task admission.
func (s *Service) Resolve(ctx context.Context, query ResolveQuery) (*ResolveResult, error) {
	raw, nowMillis := query.Settings, query.NowMillis
	if s == nil || s.decoder == nil || s.resolver == nil || ctx == nil || ctx.Err() != nil {
		return fail(Unavailable)
	}
	if len(raw) > MaxSnapshotBytes || nowMillis < -maxSafe || nowMillis > maxSafe {
		return fail(Invalid)
	}
	facts, err := s.decoder.Decode(append([]byte(nil), raw...))
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	if err != nil {
		return fail(Invalid)
	}
	if facts.Status == "settings-invalid" {
		return &ResolveResult{Status: Absent}, nil
	}
	if facts.Status != "parsed" {
		return fail(Invalid)
	}
	r, h := facts.NativeHosts.Route, facts.NativeHosts.Host
	if r == nil || h == nil || text(r["harness"]) != "codex" {
		return &ResolveResult{Status: Absent}, nil
	}
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	resolution, err := s.resolver.ResolveTaskSourceModel(ctx, append([]byte(nil), facts.Tasks...))
	if ctx.Err() != nil || err != nil {
		return fail(Unavailable)
	}
	switch resolution.Status {
	case "config-missing", "config-invalid", "harness-missing", "harness-unsupported", "model-missing":
		if resolution.Selection != nil {
			return fail(Unavailable)
		}
		return &ResolveResult{Status: Absent}, nil
	case "ready":
		if !validModel(resolution.Selection) {
			return fail(Unavailable)
		}
	default:
		return fail(Unavailable)
	}
	source := derive(facts, nowMillis, resolution.Selection, query.JournalOnly)
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	if source == nil {
		return &ResolveResult{Status: Absent}, nil
	}
	result := &ResolveResult{Status: Available, Source: source}
	if !query.JournalOnly && facts.Setup.Reachable == "reachable" && !facts.Setup.OutcomeUnknown {
		thread, turn := text(r["observeThreadId"]), text(r["observeTurnId"])
		if thread != "" && turn != "" {
			result.Read = &ReadReference{ThreadID: thread, TurnID: turn}
		}
	}
	if ctx.Err() != nil {
		return fail(Unavailable)
	}
	return result, nil
}

func fail(code string) (*ResolveResult, error) { return nil, &Failure{Code: code} }

func derive(f client.TaskCurrentSettingsFacts, now int64, model *capability.TaskSourceModelSelection, journalOnly bool) *CodexSource {
	r, h := f.NativeHosts.Route, f.NativeHosts.Host
	if !closed(r, "transport socketPath expectedCodexHome workspaceId projectId projectRoot projectIdentity gitCommonDirectory execution harness computerGeneration hostGeneration approvedAt expiresAt", "observeThreadId observeTurnId writerIdentity") || text(r["transport"]) != "codex-shared-proxy/v1" || !validReference(r) {
		return nil
	}
	if !uuid.V4(text(r["workspaceId"])) || !uuid.V4(text(r["projectId"])) || !identity(r["projectIdentity"]) {
		return nil
	}
	if _, present := r["writerIdentity"]; present && !identity(r["writerIdentity"]) {
		return nil
	}
	if !closed(h, "executablePath executableSha256 version protocol schemaSha256 localVerification", "verifiedAt taskSource liveVerification agentVerification") || !versionPattern.MatchString(text(h["version"])) || text(h["protocol"]) != protocol {
		return nil
	}
	if !digest.Valid(text(h["executableSha256"])) || !digest.Valid(text(h["schemaSha256"])) {
		return nil
	}
	if _, ok := timestamp(text(h["verifiedAt"])); !ok {
		return nil
	}
	var w *client.TaskCurrentWorkspace
	for i := range f.Computer.Workspaces {
		if f.Computer.Workspaces[i].WorkspaceID == text(r["workspaceId"]) {
			if w != nil {
				return nil
			}
			w = &f.Computer.Workspaces[i]
		}
	}
	if w == nil || !identity(w.RootIdentity) || (!journalOnly && (w.GitHistoryApproved == nil || !*w.GitHistoryApproved)) || len(w.ExcludedPaths) != 0 || (w.Access != "read" && w.Access != "write") {
		return nil
	}
	git, v, record := obj(w.GitMetadata), obj(f.Setup.Verified), obj(h["taskSource"])
	if !closed(git, "gitDirectory commonDirectory", "") || !closed(record, "hostGeneration localVerification evidence", "") {
		return nil
	}
	if !journalOnly {
		if !closed(v, "profile configRevision workspaceId runtimeGeneration buildId protocol verifiedAt", "") {
			return nil
		}
		for _, k := range []string{"profile", "runtimeGeneration", "protocol"} {
			if !nonempty(text(v[k]), 160) {
				return nil
			}
		}
		if !digest.Valid(text(v["buildId"])) {
			return nil
		}
		if _, ok := timestamp(text(v["verifiedAt"])); !ok {
			return nil
		}
	}
	execution := obj(r["execution"])
	if !closed(execution, "sandbox approvalPolicy", "") {
		return nil
	}
	sandbox, approval := text(execution["sandbox"]), text(execution["approvalPolicy"])
	if (sandbox != "read-only" && sandbox != "workspace-write") || (approval != "untrusted" && approval != "on-request") || (sandbox == "workspace-write" && w.Access != "write") {
		return nil
	}
	hostGeneration, hgOK := generation(f.NativeHosts.Generation)
	computerGeneration, cgOK := generation(f.Computer.Generation)
	routeHost, rhOK := positive(r["hostGeneration"])
	routeComputer, rcOK := positive(r["computerGeneration"])
	recordHost, reOK := positive(record["hostGeneration"])
	verifiedComputer, vcOK := positive(v["configRevision"])
	if !hgOK || !cgOK || !rhOK || !rcOK || !reOK || routeHost != hostGeneration || recordHost != hostGeneration || text(git["commonDirectory"]) != text(r["gitCommonDirectory"]) {
		return nil
	}
	if journalOnly {
		// The route predates command withdrawal. Keep its original generation
		// and physical witness, without claiming current setup verification.
		if routeComputer >= computerGeneration || !identity(r["writerIdentity"]) {
			return nil
		}
		verifiedComputer, v = 0, nil
	} else if !vcOK || routeComputer != computerGeneration || verifiedComputer != computerGeneration || text(v["workspaceId"]) != text(r["workspaceId"]) {
		return nil
	}
	if !local(h["localVerification"]) || !local(record["localVerification"]) {
		return nil
	}
	l, rl := obj(h["localVerification"]), obj(record["localVerification"])
	if text(l["executableSha256"]) != text(h["executableSha256"]) || text(l["schemaSha256"]) != text(h["schemaSha256"]) {
		return nil
	}
	for _, k := range []string{"executableSha256", "schemaSha256", "buildId", "verifiedAt"} {
		if text(l[k]) != text(rl[k]) {
			return nil
		}
	}
	evidence := obj(record["evidence"])
	if !closed(evidence, "handoff followup", "") {
		return nil
	}
	handoff, followup := obj(evidence["handoff"]), obj(evidence["followup"])
	if !witness(handoff, h, false) || !witness(followup, h, true) || text(handoff["status"]) != "supported" {
		return nil
	}
	hc := obj(handoff["contract"])
	if text(hc["version"]) != text(h["version"]) || text(hc["protocol"]) != text(h["protocol"]) || !yes(hc["projectBoundCreateStatus"]) || text(hc["schemaSha256"]) == text(h["schemaSha256"]) {
		return nil
	}
	var follow *Followup
	if text(followup["status"]) == "supported" {
		fc := obj(followup["contract"])
		if text(fc["baseSchemaSha256"]) != text(hc["schemaSha256"]) || text(fc["schemaSha256"]) == text(hc["schemaSha256"]) || text(fc["schemaSha256"]) == text(h["schemaSha256"]) {
			return nil
		}
		follow = &Followup{Kind: text(fc["kind"]), Protocol: text(fc["protocol"]), BaseSchemaSHA256: text(fc["baseSchemaSha256"]), SchemaSHA256: text(fc["schemaSha256"])}
	} else if text(followup["code"]) == "CODEX_HOST_TASK_SOURCE_CHANGED" {
		return nil
	}
	paths := []string{text(h["executablePath"]), text(r["socketPath"]), text(r["expectedCodexHome"]), text(r["projectRoot"]), text(r["gitCommonDirectory"]), w.Root, text(git["commonDirectory"]), text(git["gitDirectory"])}
	for i, p := range paths {
		if !path(p) {
			return nil
		}
		if i < 7 && len(p) > 4096 {
			return nil
		}
	}
	granted, grOK := timestamp(text(r["approvedAt"]))
	expires, exOK := positive(r["expiresAt"])
	if !grOK || !exOK || expires > maxDate || expires <= granted || expires-granted > 43200000 || now < granted || now >= expires {
		return nil
	}
	// The old producer finally validates TaskCodexSource. Its wire UTC format
	// admits only years 1..9999, although saved evidence admits all JS ISO years.
	grantedISO, expiryISO := text(r["approvedAt"]), iso(expires)
	if len(grantedISO) != 24 || grantedISO[:4] == "0000" || len(expiryISO) != 24 || expiryISO[:4] == "0000" {
		return nil
	}
	if !wireIDPattern.MatchString(model.ModelAlias) || !wireIDPattern.MatchString(model.Model) {
		return nil
	}
	// Path-bound approval: the route's frozen live writer witness, when
	// recorded, replaces the saved pair a reboot can renumber.
	projectIdentity, writerIdentity := obj(r["projectIdentity"]), obj(w.RootIdentity)
	if frozen, present := r["writerIdentity"]; present {
		writerIdentity = obj(frozen)
	}
	out := &CodexSource{
		ProjectID:                  text(r["projectId"]),
		WorkspaceID:                text(r["workspaceId"]),
		Project:                    Root{Path: text(r["projectRoot"]), Device: text(projectIdentity["device"]), Inode: text(projectIdentity["inode"]), GitCommonDirectory: text(r["gitCommonDirectory"])},
		Writer:                     Root{Path: w.Root, Device: text(writerIdentity["device"]), Inode: text(writerIdentity["inode"]), GitCommonDirectory: text(git["commonDirectory"])},
		ModelAlias:                 model.ModelAlias,
		Model:                      model.Model,
		ConfigDigest:               model.ConfigSHA256,
		ExecutablePath:             text(h["executablePath"]),
		ExecutableSHA256:           text(h["executableSha256"]),
		Protocol:                   text(hc["protocol"]),
		BaseSchemaSHA256:           text(h["schemaSha256"]),
		HandoffSchemaSHA256:        text(hc["schemaSha256"]),
		Followup:                   follow,
		SocketPath:                 text(r["socketPath"]),
		ExpectedCodexHome:          text(r["expectedCodexHome"]),
		Sandbox:                    sandbox,
		ApprovalPolicy:             approval,
		GrantedAt:                  grantedISO,
		ExpiresAt:                  expiryISO,
		HostGeneration:             strconv.FormatInt(hostGeneration, 10),
		ComputerGeneration:         strconv.FormatInt(computerGeneration, 10),
		GrantHostGeneration:        strconv.FormatInt(routeHost, 10),
		GrantComputerGeneration:    strconv.FormatInt(routeComputer, 10),
		VerifiedWorkspaceID:        text(v["workspaceId"]),
		VerifiedComputerGeneration: strconv.FormatInt(verifiedComputer, 10),
		Access:                     w.Access,
		ProjectBoundCreateStatus:   true,
	}
	if model.Effort != nil {
		effort := *model.Effort
		out.Effort = &effort
	}
	return out
}

func witness(w, h map[string]any, followup bool) bool {
	if !closed(w, "executablePath executableSha256 baseSchemaSha256 status", "code contract") || text(w["executablePath"]) != text(h["executablePath"]) || text(w["executableSha256"]) != text(h["executableSha256"]) || text(w["baseSchemaSha256"]) != text(h["schemaSha256"]) {
		return false
	}
	if text(w["status"]) == "unavailable" {
		if _, exists := w["contract"]; exists {
			return false
		}
		switch text(w["code"]) {
		case "CODEX_HOST_SCHEMA_UNSAFE", "CODEX_HOST_SCHEMA_INVALID", "CODEX_HOST_HANDOFF_UNAVAILABLE", "CODEX_HOST_FOLLOWUP_UNAVAILABLE", "CODEX_HOST_TASK_SOURCE_CHANGED", "CODEX_HOST_TASK_SOURCE_UNCONFIRMED":
			return true
		}
		return false
	}
	if text(w["status"]) != "supported" {
		return false
	}
	if _, exists := w["code"]; exists {
		return false
	}
	c := obj(w["contract"])
	if followup {
		return closed(c, "kind protocol baseSchemaSha256 schemaSha256", "") && text(c["kind"]) == "codex-followup-schema/v1" && text(c["protocol"]) == protocol && digest.Valid(text(c["baseSchemaSha256"])) && digest.Valid(text(c["schemaSha256"]))
	}
	return closed(c, "version protocol schemaSha256 projectBoundCreateStatus", "") && versionPattern.MatchString(text(c["version"])) && text(c["protocol"]) == protocol && digest.Valid(text(c["schemaSha256"])) && yes(c["projectBoundCreateStatus"])
}

const (
	MaxSnapshotBytes = 1 << 20
	Invalid          = "TASK_CURRENT_SOURCE_INVALID"
	Unavailable      = "TASK_CURRENT_SOURCE_UNAVAILABLE"
	Available        = "available"
	Absent           = "absent"
)

type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

type Root struct {
	Path               string
	Device             string
	Inode              string
	GitCommonDirectory string
}

type Followup struct {
	Kind             string
	Protocol         string
	BaseSchemaSHA256 string
	SchemaSHA256     string
}

type CodexSource struct {
	ProjectID                  string
	WorkspaceID                string
	Project                    Root
	Writer                     Root
	ModelAlias                 string
	Model                      string
	Effort                     *string
	ConfigDigest               string
	ExecutablePath             string
	ExecutableSHA256           string
	Protocol                   string
	BaseSchemaSHA256           string
	HandoffSchemaSHA256        string
	Followup                   *Followup
	SocketPath                 string
	ExpectedCodexHome          string
	Sandbox                    string
	ApprovalPolicy             string
	GrantedAt                  string
	ExpiresAt                  string
	HostGeneration             string
	ComputerGeneration         string
	GrantHostGeneration        string
	GrantComputerGeneration    string
	VerifiedWorkspaceID        string
	VerifiedComputerGeneration string
	Access                     string
	ProjectBoundCreateStatus   bool
}

type ReadReference struct {
	ThreadID string
	TurnID   string
}

const maxSafe int64 = 9007199254740991
const maxDate int64 = 8640000000000000
const protocol = "codex-app-server/v2"

// The pinned Settings UUID validator permits mixed-case ordinary UUIDs, but
// spells its special maximum UUID branch in lowercase only.
var threadPattern = regexp.MustCompile(`^(?:(?i:[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)
var turnPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,120}$`)
var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?$`)
var modelAliasPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[-_.][a-z0-9]+)*$`)
var modelPattern = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)
var wireIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
var effortPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
var identityPattern = regexp.MustCompile(`^[0-9]{1,20}$`)
var isoPattern = regexp.MustCompile(`^(?:[0-9]{4}|[+-][0-9]{6})-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{3}Z$`)

func text(v any) string        { s, _ := v.(string); return s }
func obj(v any) map[string]any { o, _ := v.(map[string]any); return o }
func yes(v any) bool           { b, _ := v.(bool); return b }
func closed(o map[string]any, required, optional string) bool {
	if o == nil {
		return false
	}
	for _, k := range strings.Fields(required) {
		if _, ok := o[k]; !ok {
			return false
		}
	}
	allowed := strings.Fields(required + " " + optional)
	for k := range o {
		found := false
		for _, name := range allowed {
			if k == name {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
func nonempty(s string, max int) bool {
	if s == "" || !utf8.ValidString(s) {
		return false
	}
	units := 0
	for _, r := range s {
		units += utf16.RuneLen(r)
		if units > max {
			return false
		}
	}
	return true
}
func path(s string) bool {
	if len(s) < 2 || s[0] != '/' || strings.HasSuffix(s, "/") || strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
		return false
	}
	for _, p := range strings.Split(s[1:], "/") {
		if p == "" || p == "." || p == ".." {
			return false
		}
	}
	return true
}
func identity(v any) bool {
	o := obj(v)
	return closed(o, "device inode", "") && identityPattern.MatchString(text(o["device"])) && identityPattern.MatchString(text(o["inode"]))
}

// The decoder emits coefficient/exponent tokens. Inspect their bounded decimal
// size before arithmetic: enormous exponents never expand or pass through float.
func safeNumber(v any) (int64, bool) {
	n, ok := v.(task.SettingsNumber)
	if !ok {
		return 0, false
	}
	s := string(n)
	negative := strings.HasPrefix(s, "-")
	if negative {
		s = s[1:]
	}
	i := strings.IndexByte(s, 'e')
	if i < 1 || strings.IndexByte(s[i+1:], 'e') >= 0 {
		return 0, false
	}
	coefficient, exponent := s[:i], s[i+1:]
	if len(coefficient) > 16 || !digits(coefficient) || len(exponent) < 1 || len(exponent) > 3 {
		return 0, false
	}
	e, err := strconv.Atoi(exponent)
	if err != nil || e < -16 || e > 16 {
		return 0, false
	}
	if e < 0 {
		count := -e
		if count >= len(coefficient) {
			if strings.Trim(coefficient, "0") != "" {
				return 0, false
			}
			return 0, true
		}
		if strings.Trim(coefficient[len(coefficient)-count:], "0") != "" {
			return 0, false
		}
		coefficient = coefficient[:len(coefficient)-count]
		e = 0
	}
	if len(coefficient)+e > 16 {
		return 0, false
	}
	value, err := strconv.ParseInt(coefficient, 10, 64)
	if err != nil {
		return 0, false
	}
	for range e {
		value *= 10
	}
	if value > maxSafe {
		return 0, false
	}
	if negative {
		value = -value
	}
	return value, true
}
func digits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
func generation(s string) (int64, bool) {
	if len(s) > 16 || !digits(s) || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	n, e := strconv.ParseInt(s, 10, 64)
	return n, e == nil && n > 0 && n <= maxSafe
}
func positive(v any) (int64, bool) { n, ok := safeNumber(v); return n, ok && n > 0 }

// JS toISOString uses 4 digits for 0..9999 and signed 6 digits otherwise.
func iso(ms int64) string {
	t := time.UnixMilli(ms).UTC()
	y := t.Year()
	year := fmt.Sprintf("%04d", y)
	if y < 0 {
		year = fmt.Sprintf("-%06d", -y)
	} else if y > 9999 {
		year = fmt.Sprintf("+%06d", y)
	}
	return year + t.Format("-01-02T15:04:05.000Z")
}
func timestamp(s string) (int64, bool) {
	if !isoPattern.MatchString(s) {
		return 0, false
	}
	end := 4
	if s[0] == '+' || s[0] == '-' {
		end = 7
	}
	year, err := strconv.Atoi(s[:end])
	if err != nil {
		return 0, false
	}
	// Parse calendar fields against a leap reference year, then round-trip with
	// the actual year to reject rollover dates and noncanonical extended years.
	reference, err := time.ParseInLocation("2006-01-02T15:04:05.000Z", "2000"+s[end:], time.UTC)
	if err != nil {
		return 0, false
	}
	t := time.Date(year, reference.Month(), reference.Day(), reference.Hour(), reference.Minute(), reference.Second(), reference.Nanosecond(), time.UTC)
	ms := t.UnixMilli()
	return ms, ms >= -maxDate && ms <= maxDate && iso(ms) == s
}
func local(v any) bool {
	o := obj(v)
	if !closed(o, "executableSha256 schemaSha256 buildId verifiedAt", "") {
		return false
	}
	for _, k := range []string{"executableSha256", "schemaSha256", "buildId"} {
		if !digest.Valid(text(o[k])) {
			return false
		}
	}
	_, ok := timestamp(text(o["verifiedAt"]))
	return ok
}
func validModel(s *capability.TaskSourceModelSelection) bool {
	return s != nil && s.Harness == "codex" && len(s.ModelAlias) <= 80 && modelAliasPattern.MatchString(s.ModelAlias) && len(s.Model) <= 120 && modelPattern.MatchString(s.Model) && digest.Valid(s.ConfigSHA256) && (s.Effort == nil || effortPattern.MatchString(*s.Effort))
}
func validReference(route map[string]any) bool {
	thread, hasThread := route["observeThreadId"]
	turn, hasTurn := route["observeTurnId"]
	return (!hasThread || threadPattern.MatchString(text(thread))) && (!hasTurn || (hasThread && turnPattern.MatchString(text(turn))))
}
