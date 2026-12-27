import { assertBuildIdentity } from "./build-identity-contract.mjs";
import { closedUpdateContract as contract } from "./supervised-update-contract.mjs";
import { assertGoCoreDeclaration } from "./go-core-artifact.mjs";

const SHARED_CLAIMS = Object.freeze(["version", "buildVersion", "buildId"]);

function requireValue(condition) {
  if (!condition) throw new Error("UPDATE_HELPER_GO_CORE_REQUIRED");
}

/**
 * The supervised controller runs the accepted TARGET package's Go release
 * helper. Its compiled declaration and build identity are the exact values the
 * package verifier checked the bundled binary against, captured by the
 * resource observation (`captureSupervisedUpdateResources().goCore`) inside
 * its tree-digest fences. Nothing is re-read from the mutable package path
 * here, so a declaration cannot be supplied separately from the verified
 * bytes. The claimed identity must also equal the exact build the owner
 * selected, and the runtime still measures the executable against this
 * declaration before each launch.
 *
 * A package without a compiled core cannot run a helper and refuses before
 * the predecessor is asked to quit. There is no Python alternative.
 */
export function selectSupervisedGoCore({ goCore, expected }) {
  requireValue(
    goCore !== null &&
      typeof goCore === "object" &&
      goCore.core !== null &&
      typeof goCore.core === "object" &&
      !Array.isArray(goCore.core),
  );
  const identity = assertBuildIdentity(goCore.identity);
  requireValue(
    SHARED_CLAIMS.every((key) => identity[key] === expected[key]) &&
      identity.sourceCommit === expected.sourceCommit &&
      identity.sourceTreeDigest === expected.sourceTreeDigest &&
      identity.sourceDirty === false,
  );
  const declaration = assertGoCoreDeclaration(goCore.core, identity);
  return Object.freeze({ goCoreArtifact: declaration, goCoreBuild: identity });
}

// Call only after stdout EOF and close of the original apply-closed-release process.
export function readClosedUpdateResult(
  stdout,
  bytes,
  code,
  signal,
  expected,
  recoveryId,
) {
  const unknown = new Error("UPDATE_CLOSED_RESULT_UNKNOWN");
  if (
    code !== 0 ||
    signal !== null ||
    stdout?.readableEnded !== true ||
    stdout.errored !== null ||
    !Buffer.isBuffer(bytes) ||
    bytes.length > contract.resultLimit
  ) {
    throw unknown;
  }
  let result;
  try {
    result = JSON.parse(bytes.toString("utf8"));
  } catch {
    throw unknown;
  }
  if (
    typeof recoveryId !== "string" ||
    !/^[0-9a-f]{32}$/u.test(recoveryId) ||
    result?.recoveryId !== recoveryId ||
    typeof result.profileDigest !== "string" ||
    !/^[0-9a-f]{64}$/u.test(result.profileDigest) ||
    typeof result.operationId !== "string" ||
    !/^[0-9a-f]{32}$/u.test(result.operationId) ||
    typeof result.buildId !== "string" ||
    !/^[0-9a-f]{64}$/u.test(result.buildId) ||
    result.buildId !== expected?.buildId ||
    typeof result.artifactSha256 !== "string" ||
    !/^[0-9a-f]{64}$/u.test(result.artifactSha256) ||
    result.artifactSha256 !== expected?.artifactSha256
  ) {
    throw unknown;
  }
  // Go marshals the map in key order. Exact bytes also reject duplicate keys,
  // invalid UTF-8, and anything beyond the single terminating LF.
  const record = {
    artifactSha256: result.artifactSha256,
    buildId: result.buildId,
    operationId: result.operationId,
    profileDigest: result.profileDigest,
    recoveryId: result.recoveryId,
    schema: contract.result,
    status: contract.success,
  };
  if (!bytes.equals(Buffer.from(JSON.stringify(record) + "\n"))) throw unknown;
  return Object.freeze(record);
}
