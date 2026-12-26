import { createHash } from "node:crypto";

// What `codesign` says of a signature. `run(tool, arguments)` answers
// { status, stdout, stderr }; only the caller knows where the tools are.

function fail(code, detail) {
  throw new Error(detail ? `${code}:${detail}` : code);
}

export function requireTool(run, tool, arguments_, code) {
  const answer = run(tool, arguments_);
  if (answer?.status !== 0) fail(code, answer?.stderr?.trim().slice(0, 400));
  return answer;
}

// codesign prints a requirement in its own spelling: comments for `exists`, and
// no quotes around a value that needs none.
const plain = (requirement) =>
  requirement
    .replaceAll("/* exists */", "")
    .replaceAll('"', "")
    .replace(/\s+/gu, " ")
    .trim();

function entitlementsOf(xml) {
  const text = xml.trim();
  if (text === "") return {};
  const dictionary =
    /<plist version="1\.0">\s*<dict>([\s\S]*)<\/dict>\s*<\/plist>$/u.exec(
      text,
    )?.[1] ?? (/<dict\s*\/>\s*<\/plist>$/u.test(text) ? "" : null);
  if (dictionary === null) fail("SIGNATURE_ENTITLEMENTS_UNREADABLE");
  const values = {};
  const rest = dictionary.replace(
    /<key>([^<]+)<\/key>\s*<(true|false)\s*\/>/gu,
    (_match, key, value) => {
      values[key] = value === "true";
      return "";
    },
  );
  if (rest.trim() !== "") fail("SIGNATURE_ENTITLEMENTS_UNREADABLE");
  return Object.fromEntries(
    Object.keys(values)
      .sort()
      .map((key) => [key, values[key]]),
  );
}

const line = (text, name) =>
  new RegExp(`^${name}=(.*)$`, "mu").exec(text)?.[1] ?? null;

/**
 * Proves the signature of `target` against `expected` (signing-policy.mjs) and
 * gives its facts. macOS judges the explicit requirement; the facts are read
 * besides, so that a missing hardened runtime or another right is named.
 */
export function verifiedSignature(run, target, expected) {
  const shown = run("codesign", ["-d", "--verbose=4", target]);
  const facts = `${shown?.stderr ?? ""}`;
  if (shown?.status !== 0) fail("SIGNATURE_MISSING", target);
  if (line(facts, "Signature") === "adhoc") fail("SIGNATURE_AD_HOC", target);
  if (line(facts, "TeamIdentifier") !== expected.teamId)
    fail("SIGNATURE_TEAM_REFUSED", target);
  if (line(facts, "Identifier") !== expected.identifier)
    fail("SIGNATURE_IDENTIFIER_REFUSED", target);
  const flags = /^CodeDirectory .*\bflags=0x[0-9a-f]+\(([^)]*)\)/mu.exec(facts);
  if (!flags?.[1].split(",").includes("runtime"))
    fail("SIGNATURE_RUNTIME_MISSING", target);
  if (line(facts, "Timestamp") === null)
    fail("SIGNATURE_TIMESTAMP_MISSING", target);
  requireTool(
    run,
    "codesign",
    ["--verify", "--strict", `-R=${expected.designatedRequirement}`, target],
    "SIGNATURE_INVALID",
  );
  const requirement = requireTool(
    run,
    "codesign",
    ["-d", "-r-", target],
    "SIGNATURE_REQUIREMENT_UNREADABLE",
  );
  const designated = /^(?:# )?designated => (.*)$/mu.exec(
    `${requirement.stdout}\n${requirement.stderr}`,
  )?.[1];
  if (
    designated === undefined ||
    plain(designated) !== plain(expected.designatedRequirement)
  )
    fail("SIGNATURE_REQUIREMENT_REFUSED", target);
  const { stdout } = requireTool(
    run,
    "codesign",
    ["-d", "--entitlements", "-", "--xml", target],
    "SIGNATURE_ENTITLEMENTS_UNREADABLE",
  );
  const values = entitlementsOf(stdout);
  if (JSON.stringify(values) !== JSON.stringify(expected.entitlements))
    fail("SIGNATURE_ENTITLEMENTS_REFUSED", target);
  return {
    teamId: expected.teamId,
    identifier: expected.identifier,
    designatedRequirement: expected.designatedRequirement,
    hardenedRuntime: true,
    entitlements: {
      plistSha256: createHash("sha256").update(stdout).digest("hex"),
      values,
    },
  };
}
