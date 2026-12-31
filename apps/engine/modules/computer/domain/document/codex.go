package document

import (
	"slices"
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
