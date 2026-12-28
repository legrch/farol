// What the General page says of the selected Codex.
import type { ProductSettings } from "../../../../../src/pkg/product-settings/contract";

// A handoff inspector that could not prove the schema of a version. Its other
// codes are of one check that did not finish and say nothing of the version.
const unproven = new Set([
  "CODEX_HOST_HANDOFF_UNAVAILABLE",
  "CODEX_HOST_SCHEMA_UNSAFE",
  "CODEX_HOST_SCHEMA_INVALID",
]);

/** What the owner is told about the selected Codex, when there is something. */
export function codexNotice({ nativeHosts, setup }: ProductSettings) {
  const host = nativeHosts.codex;
  const handoff = host?.taskSource?.evidence.handoff;
  return host && handoff?.status === "unavailable" && unproven.has(handoff.code)
    ? `This Codex version (${host.version}) is not supported yet.`
    : setup.hosts.unavailable;
}
