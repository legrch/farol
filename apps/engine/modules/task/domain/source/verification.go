package source

import (
	"regexp"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

const protocol = "codex-app-server/v2"

var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?$`)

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
