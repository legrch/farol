package source

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
)

const maxDate int64 = 8640000000000000

// The pinned Settings UUID validator permits mixed-case ordinary UUIDs, but
// spells its special maximum UUID branch in lowercase only.
var threadPattern = regexp.MustCompile(`^(?:(?i:[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)
var turnPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,120}$`)
var wireIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
var identityPattern = regexp.MustCompile(`^[0-9]{1,20}$`)

// Codex reports saved facts that name a Codex route and its host.
func (f Saved) Codex() bool {
	return f.Route != nil && f.Host != nil && text(f.Route["harness"]) == "codex"
}

// Read is the exact thread and turn the route names, of a host that was reached
// with no outcome left unknown.
func (f Saved) Read() *ReadReference {
	if f.Reachable == "reachable" && !f.OutcomeUnknown {
		thread, turn := text(f.Route["observeThreadId"]), text(f.Route["observeTurnId"])
		if thread != "" && turn != "" {
			return &ReadReference{ThreadID: thread, TurnID: turn}
		}
	}
	return nil
}

// Derive is the source that the saved facts admit at now under model, or nil.
func Derive(f Saved, now int64, model *Selection, journalOnly bool) *CodexSource {
	r, h := f.Route, f.Host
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
	var w *Workspace
	for i := range f.Workspaces {
		if f.Workspaces[i].WorkspaceID == text(r["workspaceId"]) {
			if w != nil {
				return nil
			}
			w = &f.Workspaces[i]
		}
	}
	if w == nil || !identity(w.RootIdentity) || (!journalOnly && (w.GitHistoryApproved == nil || !*w.GitHistoryApproved)) || len(w.ExcludedPaths) != 0 || (w.Access != "read" && w.Access != "write") {
		return nil
	}
	git, v, record := obj(w.GitMetadata), obj(f.Verified), obj(h["taskSource"])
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
	hostGeneration, hgOK := generation(f.HostGeneration)
	computerGeneration, cgOK := generation(f.ComputerGeneration)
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

func validReference(route map[string]any) bool {
	thread, hasThread := route["observeThreadId"]
	turn, hasTurn := route["observeTurnId"]
	return (!hasThread || threadPattern.MatchString(text(thread))) && (!hasTurn || (hasThread && turnPattern.MatchString(text(turn))))
}
