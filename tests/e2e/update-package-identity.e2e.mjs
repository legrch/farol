import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs/promises";
import path from "node:path";
import {
  assertCanonicalArtifactPath,
  candidatePaths,
} from "../../tooling/candidate-contract.mjs";
import { sourceIdentity } from "../../tooling/source-identity.mjs";
import { assertUpdatePackageSource } from "../../tooling/update-package-candidate.mjs";

// Real local package verification only; this is not GitHub or installed-update acceptance.
assert.equal(process.argv.length, 2, "UPDATE_PACKAGE_TEST_ARGUMENTS_INVALID");
const root = path.resolve(import.meta.dirname, "../..");
const { artifactFile, appPath } = candidatePaths(root);
const artifact = JSON.parse(await fs.readFile(artifactFile, "utf8"));
assertCanonicalArtifactPath(root, artifact);
assertUpdatePackageSource(artifact, sourceIdentity(root));
assert.ok(
  ["github-owner-beta", "github-stable"].includes(artifact.updateChannel),
);
// What an update compares with its release (domain/verification of the engine).
const expected = {
  product: artifact.product,
  bundleId: artifact.bundleId,
  version: artifact.version,
  buildVersion: artifact.buildVersion,
  updateChannel: artifact.updateChannel,
  buildId: artifact.buildId,
  sourceCommit: artifact.sourceCommit,
  sourceTreeDigest: artifact.sourceTreeDigest,
  artifactSha256: artifact.artifactSha256,
  signing: "unsigned",
  notarized: artifact.notarized,
};
const observations = [];
for (const [label, executable, entry] of [
  [
    "source",
    process.execPath,
    path.join(root, "tooling/verify-package-standalone.mjs"),
  ],
  [
    "packaged",
    path.join(
      appPath,
      "Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron",
    ),
    path.join(appPath, "Contents/Resources/app/update-package.mjs"),
  ],
]) {
  const result = spawnSync(
    executable,
    [
      entry,
      artifactFile,
      appPath,
      artifact.version,
      artifact.buildVersion,
      artifact.updateChannel,
    ],
    {
      encoding: "utf8",
      maxBuffer: 8192,
      timeout: 120_000,
      killSignal: "SIGKILL",
      env: {
        PATH: "/usr/bin:/bin",
        ELECTRON_RUN_AS_NODE: "1",
        ELECTRON_NO_ASAR: "1",
      },
    },
  );
  assert.ifError(result.error);
  assert.equal(result.signal, null);
  assert.equal(result.status, 0, result.stderr);
  const actual = JSON.parse(result.stdout);
  assert.equal(
    actual.updateChannel,
    artifact.updateChannel,
    `${label} verifier must return the measured channel`,
  );
  assert.deepEqual(
    Object.fromEntries(
      Object.keys(expected).map((field) => [field, actual[field]]),
    ),
    expected,
    `${label} measured identity must satisfy the updater`,
  );
  observations.push({
    verifier: label,
    exit: result.status,
    identity: actual,
  });
}
process.stdout.write(
  JSON.stringify({ result: "PASS", observations, liveGithub: "NOT_RUN" }) +
    "\n",
);
