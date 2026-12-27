// The frame, inherited descriptors and reply cross real process boundaries.
// Attestation, closure and apply are doubles. All cases exercise real capture
// on disposable files, without installing, restoring or launching a helper.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { once } from "node:events";
import { renameSync, writeFileSync, readFileSync } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { mock } from "node:test";
import { treeDigest } from "../../../../tooling/artifact-digest.mjs";
import { closedUpdateContract } from "../../../../tooling/supervised-update-contract.mjs";
import { readClosedUpdateResult } from "../../../../tooling/supervised-update-go-core.mjs";
import { createBuildIdentity } from "../../../../tooling/build-identity-contract.mjs";

const [binary, root] = process.argv.slice(2);
const scenario = process.env.FIXTURE_REPLY;
const interrupted = scenario === "launch-recorded-interrupted";
const writing = scenario === "launch-recorded-writing";
const ownerFile = path.join(root, "owner.json");
if (scenario === "reopen" || scenario === "reopen-writing") {
  const { readClosedAttempt } =
    await import("../../../../tooling/supervised-update-attempt.mjs");
  const { evidence, directory } = JSON.parse(
    await fs.readFile(ownerFile, "utf8"),
  );
  const observed = readClosedAttempt(evidence);
  assert.deepEqual(observed, { status: "unconfirmed", root: directory });
  if (scenario === "reopen-writing") {
    assert.deepEqual(await fs.readdir(observed.root), []);
  } else {
    const receipt = JSON.parse(
      await fs.readFile(path.join(observed.root, "preservation.json"), "utf8"),
    );
    assert.equal(receipt.schema, "farol.closed-installed-pair-preservation/1");
  }
  const previous = path.join(
    root,
    "recovery",
    "farol-closed-pair-" + "0".repeat(32),
    "preservation.json",
  );
  assert.equal(await fs.readFile(previous, "utf8"), "earlier attempt");
  process.exit(0);
}
const recorded = scenario.startsWith("launch-recorded");
const occupied = scenario === "launch-recorded-occupied";
const stale = scenario === "launch-recorded-stale";
const changedBefore = scenario === "launch-recorded-before";
const changedAfter = scenario === "launch-recorded-after";
const refused = occupied || stale || changedBefore;
const lost =
  scenario === "lost" ||
  scenario === "launch-lost" ||
  scenario === "launch-recorded-lost";
const afterApp = scenario === "launch-after-app";
const partial =
  scenario === "launch-partial" ||
  scenario === "launch-recorded-partial" ||
  afterApp;
const build = createBuildIdentity({
  version: "0.1.1-owner.beta.1",
  buildVersion: "2",
  updateChannel: "github-owner-beta",
  sourceCommit: "a".repeat(40),
  sourceTreeDigest: "b".repeat(64),
  sourceDirty: false,
  builtAt: "2026-01-01T00:00:00.000Z",
});
const core = {
  schema: "farol-core-artifact/1",
  build: {
    buildId: build.buildId,
    sourceSHA: build.sourceCommit,
    sourceTreeDigest: build.sourceTreeDigest,
    platform: { goos: "darwin", goarch: "arm64" },
  },
  binary: { path: "farol-backend", size: 64, sha256: "c".repeat(64) },
};
let observations = 0;
mock.module("../../../../tooling/verify-package-content.mjs", {
  exports: {
    verifyPackageContent: async ({ artifact, onVerifiedGoCore }) => {
      observations++;
      onVerifiedGoCore({ core, identity: build });
      return { ...artifact, signing: "unsigned", notarized: false };
    },
  },
});
const { captureSupervisedUpdateResources } =
  await import("../../../../tooling/supervised-update-resources.mjs");
const application = path.join(root, "test package", "Farol.app");
const artifactFile = path.join(root, "test package", "artifact.json");
const privateDirectory = path.join(root, "private");
const recoveryParent = path.join(root, "recovery");
for (const dir of [application, privateDirectory, recoveryParent])
  await fs.mkdir(dir, { recursive: true, mode: 0o700 });
await fs.writeFile(path.join(application, "sample"), "synthetic package\n", {
  mode: 0o600,
});
const expected = {
  version: build.version,
  buildVersion: build.buildVersion,
  buildId: build.buildId,
  sourceCommit: build.sourceCommit,
  sourceTreeDigest: build.sourceTreeDigest,
  artifactSha256: await treeDigest(application),
};
await fs.writeFile(
  artifactFile,
  JSON.stringify({ ...build, ...expected, schema: 7 }, null, 2) + "\n",
  { mode: 0o600 },
);
const selection = { artifactFile, appPath: application, expected };
const source = {
  version: "0.1.0-owner.beta.1",
  buildId: "1".repeat(64),
  digest: "76e6d78e06754c6b43fc8a68ebdb17b9a953713528122e0cd67cb150c4e5da13",
};
const manifest = {
  schema: "farol.github-release/1",
  repository: "legrch/farol",
  channel: "owner-beta",
  product: "Farol",
  bundleId: build.bundleId,
  ...expected,
  archiveSha256: "d".repeat(64),
  archiveName: "Farol-0.1.1-owner.beta.1-darwin-arm64.zip",
  archiveSize: 123,
  platform: "darwin",
  arch: "arm64",
  signing: "unsigned",
  notarized: false,
  sourceDirty: false,
};
const request = {
  expectedSource: source,
  archivePath: path.join(root, manifest.archiveName),
  manifest,
  privateDirectory,
  recoveryParent,
};
const profile = await fs.stat(root, { bigint: true });
const marker = path.join(root, "profile.json");
const raw = Buffer.from(
  '{"schema":"farol-native-profile/2","profileId":"fixture","computerId":"other"}\n',
);
await fs.writeFile(marker, raw, { mode: 0o600 });
const opened = await fs.open(marker, "r");
const markerStat = await opened.stat({ bigint: true });
const markerSha256 = createHash("sha256")
  .update(
    "farol.profile-marker/1\n" + markerStat.dev + "\n" + markerStat.ino + "\n",
  )
  .update(raw)
  .digest("hex");
const args = [
  "-test.run=^TestClosedHostTransport$",
  "--",
  "closed-host-child",
  "--profile",
  "fixture",
  "--profile-root",
  root,
  "--profile-device",
  String(profile.dev),
  "--profile-inode",
  String(profile.ino),
  "--expected-build",
  build.buildId,
];
try {
  if (scenario.startsWith("launch")) {
    await runLauncher();
  } else {
    await runBorrowed();
  }
} finally {
  await opened.close();
}

async function readReceipt(directory) {
  const value = JSON.parse(
    await fs.readFile(path.join(directory, "preservation.json"), "utf8"),
  );
  assert.deepEqual(value.source, source);
  assert.match(value.profileDigest, /^[a-f0-9]{64}$/u);
  return value;
}

async function runBorrowed() {
  const resources = await captureSupervisedUpdateResources(selection);
  const scratch = await fs.open(privateDirectory, "r");
  try {
    const recovery = await fs.open(recoveryParent, "r");
    try {
      let calls = 0;
      let attempt;
      const launch = async ({
        frame,
        applicationFD,
        metadataFD,
        recoveryRoot,
      }) => {
        calls++;
        const sent = JSON.parse(frame);
        assert.deepEqual(Object.keys(sent), closedUpdateContract.requestFields);
        const { recoveryId } = sent;
        assert.match(recoveryId, /^[0-9a-f]{32}$/u);
        assert.equal(
          recoveryRoot,
          path.join(recoveryParent, "farol-closed-pair-" + recoveryId),
        );
        attempt = recoveryRoot;
        const child = spawn(binary, args, {
          cwd: root,
          stdio: [
            "ignore",
            "pipe",
            "inherit",
            "pipe",
            applicationFD,
            metadataFD,
            scratch.fd,
            recovery.fd,
          ],
          timeout: 10000,
        });
        const closed = once(child, "close");
        const chunks = [];
        child.stdout.on("data", (chunk) => chunks.push(chunk));
        child.stdio[3].end(frame);
        const [code, signal] = await closed;
        assert.equal(signal, null);
        assert.equal(code, lost ? 79 : 0);
        const line = Buffer.concat(chunks);
        if (lost) assert.equal(line.length, 0);
        else
          assert.deepEqual(
            Object.keys(JSON.parse(line.toString("utf8"))),
            closedUpdateContract.resultFields,
          );
        const result = readClosedUpdateResult(
          child.stdout,
          line,
          code,
          signal,
          expected,
          recoveryId,
        );
        const receipt = await readReceipt(recoveryRoot);
        assert.equal(Object.isFrozen(result), true);
        assert.deepEqual(result, {
          recoveryId,
          profileDigest: receipt.profileDigest,
          schema: "farol.closed-update-result/1",
          status: "verified_closed",
          operationId: "3".repeat(32),
          buildId: expected.buildId,
          artifactSha256: expected.artifactSha256,
        });
        // A complete reply alone is insufficient if its process exit is lost.
        assert.throws(
          () =>
            readClosedUpdateResult(
              child.stdout,
              line,
              null,
              null,
              expected,
              recoveryId,
            ),
          /UPDATE_CLOSED_RESULT_UNKNOWN/u,
        );
      };
      if (lost) {
        const previous = "farol-closed-pair-" + "0".repeat(32);
        const earlier = path.join(
          recoveryParent,
          previous,
          "preservation.json",
        );
        await fs.mkdir(path.dirname(earlier), { mode: 0o700 });
        await fs.writeFile(earlier, "earlier attempt", { mode: 0o400 });
        await assert.rejects(
          resources.withClosedUpdate(request, markerSha256, launch),
          (error) =>
            error.message === "SUPERVISED_RESOURCES_SELECTION_UNKNOWN" &&
            error.cause?.message === "UPDATE_CLOSED_RESULT_UNKNOWN",
        );
        // Only the locator retained before spawn identifies this attempt.
        // A receipt cannot turn the unanswered update into a success.
        assert.equal(await fs.readFile(earlier, "utf8"), "earlier attempt");
        assert.deepEqual((await fs.readdir(recoveryParent)).sort(), [
          previous,
          path.basename(attempt),
        ]);
        const read = (file) => fs.readFile(path.join(attempt, file), "utf8");
        const receipt = JSON.parse(await read("preservation.json"));
        assert.equal(
          receipt.schema,
          "farol.closed-installed-pair-preservation/1",
        );
        assert.deepEqual(receipt.source, source);
        assert.equal(await read("Farol.app/Contents/run"), "run");
        assert.equal(
          await read("profile/farol-state/config.json"),
          '{"enabled":true}',
        );
      } else {
        await resources.withClosedUpdate(request, markerSha256, launch);
      }
      await assert.rejects(
        resources.withClosedUpdate(request, markerSha256, launch),
        /SELECTION_SPENT/u,
      );
      assert.equal(calls, 1);
      assert.equal(observations, lost ? 2 : 3);
      assert.ok((await scratch.stat()).isDirectory());
      assert.ok((await recovery.stat()).isDirectory());
    } finally {
      await recovery.close();
    }
  } finally {
    await scratch.close();
  }
}

// The owner issues the locator independently, before the supervisor runs.
async function saveAttempt() {
  const recoveryId = randomBytes(16).toString("hex");
  const parent = await fs.stat(recoveryParent, { bigint: true });
  const file = path.join(recoveryParent, "farol-closed-attempt-" + recoveryId);
  const bytes =
    JSON.stringify({
      schema: "farol.closed-update-attempt/1",
      recoveryId,
      parentDevice: String(parent.dev),
      parentInode: String(parent.ino),
      profileMarkerSha256: markerSha256,
      sourceBuildId: source.buildId,
      sourceDigest: source.digest,
      targetBuildId: expected.buildId,
      targetDigest: expected.artifactSha256,
      archiveSha256: stale ? "c".repeat(64) : manifest.archiveSha256,
    }) + "\n";
  await fs.writeFile(file, bytes, { flag: "wx", mode: 0o600, flush: true });
  return {
    evidence: Object.freeze({
      file,
      sha256: createHash("sha256").update(bytes).digest("hex"),
    }),
    directory: path.join(recoveryParent, "farol-closed-pair-" + recoveryId),
  };
}

// Exercise the real supervisor's one-shot frame, child lifetime and result
// handling. The real compatibility check receives synthetic approvals in
// this scenario's Node process only. No file from the target is executed.
async function runLauncher() {
  const previous = "farol-closed-pair-" + "0".repeat(32);
  const earlier = path.join(recoveryParent, previous, "preservation.json");
  await fs.mkdir(path.dirname(earlier), { mode: 0o700 });
  await fs.writeFile(earlier, "earlier attempt", { mode: 0o400 });
  const saved = recorded ? await saveAttempt() : undefined;
  if (interrupted || writing) {
    await fs.writeFile(ownerFile, JSON.stringify(saved), {
      mode: 0o600,
      flag: "wx",
      flush: true,
    });
  }
  let locator = saved?.directory;
  if (occupied) await fs.mkdir(locator, { mode: 0o700 });
  const replaceEvidence = () => {
    const file = saved.evidence.file;
    const bytes = readFileSync(file);
    renameSync(file, path.join(root, "original-attempt"));
    writeFileSync(file, bytes, { flag: "wx", mode: 0o600 });
  };
  let launches = 0;
  let published = false;
  function interrupt() {
    assert.equal(launches, 1);
    assert.equal(published, false);
    process.exit(79);
  }
  let closed = false;
  let profileReleased = false;
  let measured = 0;
  const executable = path.join(
    application,
    "Contents/Resources/app/farol-backend",
  );
  mock.module("../../../../src/pkg/kernel/infra/artifact.ts", {
    exports: {
      createCoreArtifactVerifier: () => ({
        verifyCoreExecutable: (artifact, input) => {
          assert.deepEqual(artifact, core);
          assert.equal(input.artifactRoot, path.dirname(executable));
          assert.equal(closed, measured !== 0);
          measured++;
          if (changedBefore && measured === 1) replaceEvidence();
          if (changedAfter && measured === 2) replaceEvidence();
          return executable;
        },
      }),
    },
  });
  const qualifyClosedProfile = mock.fn(() => ({
    markerSha256,
    beforeSpawn: () => ({
      state: "qualified",
      binding: {
        profileId: "fixture",
        root,
        device: String(profile.dev),
        inode: String(profile.ino),
      },
    }),
    close: () => {
      assert.equal(closed, !refused);
      profileReleased = true;
      return { state: "closed" };
    },
  }));
  mock.module("../../../../tooling/supervised-update-profile.mjs", {
    exports: { qualifyClosedProfile },
  });
  mock.module("node:child_process", {
    exports: {
      spawn: (file, argv, options) => {
        launches++;
        assert.ok(locator);
        assert.equal(file, executable);
        assert.deepEqual(argv, ["apply-closed-release", ...args.slice(3)]);
        assert.deepEqual(
          argv.filter((_, index) => index % 2 === 1),
          closedUpdateContract.flags,
        );
        assert.equal(measured, 1);
        assert.equal(options.stdio.length, 8);
        const child = spawn(binary, [...args.slice(0, 3), ...argv.slice(1)], {
          ...options,
          // Only the synthetic process receives these extra test channels.
          stdio: writing ? [...options.stdio, "pipe", 3, 4] : options.stdio,
          env: {
            ...options.env,
            FIXTURE_REPLY: writing
              ? "writing"
              : afterApp
                ? "after-app"
                : partial
                  ? "partial"
                  : lost
                    ? "lost"
                    : "success",
          },
        });
        if (writing) {
          child.stdio[8].once("data", (bytes) => {
            assert.deepEqual(bytes, Buffer.from([1]));
            interrupt();
          });
        }
        child.once("close", (code, signal) => {
          assert.equal(signal, null);
          assert.equal(code, lost || partial ? 79 : 0);
          assert.equal(profileReleased, false);
          // The Go child has exited, but the supervisor hasn't handled close.
          if (interrupted) interrupt();
          closed = true;
        });
        return child;
      },
    },
  });
  const wrongContract = scenario === "launch-wrong-contract";
  const approval = Object.freeze({
    schema: "farol.closed-update-approval/1",
    buildId: expected.buildId,
    artifactSha256: expected.artifactSha256,
    binarySha256: core.binary.sha256,
    contractSha256: wrongContract
      ? "0".repeat(64)
      : "11f84d97c3f34490bfef8c6750dd458d6444d72e5de5d3316313d055f93ab2a8",
  });
  mock.module("../../../../tooling/supervised-update-approvals.mjs", {
    exports: { closedUpdateApprovals: Object.freeze([approval]) },
  });
  const { prepareClosedUpdate } =
    await import("../../../../tooling/supervised-update-launch.mjs");
  const remember = mock.fn((directory) => {
    assert.equal(launches, 0);
    assert.equal(locator, undefined);
    assert.equal(path.dirname(directory), recoveryParent);
    assert.match(path.basename(directory), /^farol-closed-pair-[0-9a-f]{32}$/u);
    locator = directory;
    return true;
  });
  if (wrongContract) {
    await assert.rejects(
      prepareClosedUpdate(selection),
      /^Error: UPDATE_CLOSED_LAUNCH_REFUSED$/u,
    );
    assert.ok(observations > 0);
    assert.equal(qualifyClosedProfile.mock.callCount(), 0);
    assert.equal(measured, 0);
    assert.equal(launches, 0);
    assert.equal(remember.mock.callCount(), 0);
    assert.deepEqual(await fs.readdir(recoveryParent), [previous]);
    assert.equal(await fs.readFile(earlier, "utf8"), "earlier attempt");
    return;
  }
  const run = await prepareClosedUpdate(selection);
  const custody = saved?.evidence ?? remember;
  const attempt = run(request, custody);
  const markPublished = () => {
    published = true;
  };
  attempt.result.then(markPublished, markPublished);
  if (refused) {
    await assert.rejects(
      attempt.result,
      /^Error: UPDATE_CLOSED_LAUNCH_REFUSED$/u,
    );
    await attempt.settled;
    assert.equal(launches, 0);
    assert.equal(measured, changedBefore ? 1 : 0);
    assert.ok(profileReleased);
    assert.throws(() => run(request, custody), /UPDATE_CLOSED_LAUNCH_SPENT/u);
    assert.equal(await fs.readFile(earlier, "utf8"), "earlier attempt");
    if (occupied) assert.deepEqual(await fs.readdir(locator), []);
    else await assert.rejects(fs.lstat(locator), { code: "ENOENT" });
    return;
  }
  if (lost || partial || changedAfter) {
    await assert.rejects(
      attempt.result,
      /^Error: UPDATE_CLOSED_RESULT_UNKNOWN$/u,
    );
    if (afterApp) {
      assert.deepEqual(await fs.readdir(locator), ["Farol.app"]);
      assert.equal(
        await fs.readFile(path.join(locator, "Farol.app/Contents/run"), "utf8"),
        "run",
      );
    } else if (partial) assert.deepEqual(await fs.readdir(locator), []);
    else await readReceipt(locator);
    assert.deepEqual(attempt.recovery(), {
      status: "unconfirmed",
      root: locator,
    });
  } else {
    assert.deepEqual(await attempt.result, {
      schema: "farol.closed-update-result/1",
      status: "verified_closed",
      operationId: "3".repeat(32),
      buildId: expected.buildId,
      artifactSha256: expected.artifactSha256,
    });
    const receipt = await readReceipt(locator);
    assert.deepEqual(attempt.recovery(), {
      status: "verified",
      root: locator,
      operationId: "3".repeat(32),
      profileDigest: receipt.profileDigest,
    });
    assert.equal(measured, 2);
    assert.equal(observations, 4);
  }
  assert.ok(profileReleased);
  await attempt.settled;
  assert.equal(await fs.readFile(earlier, "utf8"), "earlier attempt");
  const entries = [previous, path.basename(locator)];
  if (saved) {
    entries.push(path.basename(saved.evidence.file));
    // Reopen from the owner's evidence alone, even for a completed pair.
    const { readClosedAttempt } =
      await import("../../../../tooling/supervised-update-attempt.mjs");
    const reopened = readClosedAttempt(saved.evidence);
    assert.ok(Object.isFrozen(reopened));
    assert.deepEqual(reopened, { status: "unconfirmed", root: locator });
    assert.equal(remember.mock.callCount(), 0);
  }
  assert.deepEqual((await fs.readdir(recoveryParent)).sort(), entries.sort());
  assert.throws(() => run(request, custody), /LAUNCH_SPENT/u);
  assert.equal(launches, 1);
}
