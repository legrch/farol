import { confirmedGuide, folderGuide } from "./lib/folder-guide.ts";
import { productBundleName } from "../../tooling/harness-identity.ts";
import { desktopIdentity as harnessDesktopIdentity } from "../../tooling/harness-identity.ts";
/**
 * SOURCE-ONLY preparation: this file never builds or packages an application.
 * Native execution is opt-in and belongs to the caller's exclusive native lane.
 *
 * node tests/e2e/go-core-startup.e2e.mjs --self-test
 * node tests/e2e/go-core-startup.e2e.mjs [--check|--run-native]
 *   --candidate-root /absolute/_output/build/app --source-sha <SHA>
 *   --build-id <buildId> [--dependency-root /absolute/node_modules] [--reopen] [--read-discard] [--edit-snapshot]
 * --window-close-reopen adds a hidden same-process window close/activate/reopen
 * Ordinary Quit is recorded separately; unconfirmed profiles are quarantined.
 * Or replace --candidate-root with:
 *   --packaged /absolute/Product.app --artifact-metadata /absolute/artifact.json
 *   --artifact-sha <independently selected artifactSha256>
 *
 * Fresh-only by default. Packaged --reopen opts into one same-build successor
 * after confirmed clean retirement, at the same disposable E2E profile.
 * No Send or live authentication. Never retry an unknown launch.
 * --read-discard requires packaged --reopen and selects a separate grant-bearing
 * read-preview -> explicit Discard -> Quit -> retained-settings reopen journey.
 * Read-discard alone verifies fixture readiness; model/account scope and Send
 * are excluded.
 * Missing denied/revoked witnesses are reported, never counted as passes.
 * --edit-snapshot requires packaged --reopen --read-discard. Before the original
 * journey: normal write grant -> Verify -> Prepare metadata -> exact Cancel ->
 * restore read grant -> Verify. No Apply/observe/ACK;
 * this bounded snapshot mode uses existing preload configure.
 * --settings-idle-delay requires packaged --reopen and excludes other journeys.
 * Each hidden real Electron host blocks its main event loop for 16 seconds,
 * then completes normal Settings/Go retirement without replacing the backend.
 */
import assert from "node:assert/strict";

import { createHash, randomUUID } from "node:crypto";
import { once } from "node:events";
import fs from "node:fs/promises";
import { createRequire } from "node:module";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { assertBuildIdentity } from "../../tooling/build-identity-contract.mjs";
import {
  BUILD_ENTRIES,
  verifyBuildEntries,
  verifyInputManifest,
} from "../../tooling/build-contract.mjs";
import {
  GO_CORE_ENTRIES,
  verifyGoCoreArtifact,
} from "../../tooling/go-core-artifact.mjs";
import { sourceIdentity } from "../../tooling/source-identity.mjs";
import {
  TREE_DIGEST_VERSION,
  treeDigest,
} from "../../tooling/artifact-digest.mjs";
import {
  ELECTRON_RUNTIME,
  assertRuntimeObservation,
  observeElectronRuntime,
} from "../../tooling/runtime-contract.mjs";

import {
  readCanary,
  previewWitness,
  readJournalWitness,
  approvedSettingsWitness,
  readAccessWitness,
  legacyPreviewWitness,
  retainedApprovedSettings,
  readWitnessSelfTest,
  consumedReadHandoffWitness,
} from "./fixtures/go-read-discard-witness.mjs";
import {
  settingsExcludedCanaries,
  settingsAuthorityWitness,
  settingsListWitness,
  settingsWitnessSelfTest,
} from "./lib/computer-settings-witness.mjs";

import {
  snapshotLimits,
  snapshotAuthorityWitness,
  settingsSnapshotWitness,
  snapshotUnchangedWitness,
  snapshotCancelWitness,
  snapshotWitnessSelfTest,
} from "./lib/settings-snapshot-witness.mjs";

import { browserFailureCollector } from "./lib/browser-failure-witness.mjs";
import { readOwnedChildProcesses } from "./runtime-process.mjs";
import {
  parseNativeExecutableWitness,
  nativeExecutableWitness,
  qualifyDesktopMain,
} from "./lib/desktop-main-identity.mjs";

const root = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "../..",
);
const hash = (bytes) => createHash("sha256").update(bytes).digest("hex");
const hex40 = /^[a-f0-9]{40}$/u;
const hex64 = /^[a-f0-9]{64}$/u;

const contract = Object.freeze({
  schema: "farol-go-core-startup-harness/1",
  applicationUnderTest:
    "Actual production-built apps/desktop/boot/run.ts (main.cjs)",
  scenario:
    "Fresh unconfigured normal startup -> ready -> configuration rename with no grant -> Settings/Appearance -> Quit",
  windowCloseReopen:
    "Fresh zero-authority Settings/Appearance -> hidden shell close -> zero windows with desktop process alive -> existing activate handler -> a different hidden shell with retained settings and unchanged Go journal generation -> ordinary confirmed Quit. No native focus or signed-in provider proof",
  backendWitness:
    "Production-created go-core/profile.json and computer/computer-access.json, read independently; unchanged zero authority through closure",
  providerWitness: "The controlled fixture Send ledger must stay at zero.",
  modes: ["--contract", "--self-test", "--check", "--run-native"],
  nativeAuthority:
    "Explicit --run-native; caller owns the exclusive native lane",
  reopen:
    "Packaged --reopen only: confirmed first Quit -> same sealed artifact/profile -> retained computerId/Graphite -> new journal backend generation -> second confirmed Quit; no retry after refused/unknown outcomes",
  settingsIdleDelay:
    "Explicit packaged --reopen --settings-idle-delay: on each of two hidden hosts, block the actual Electron main event loop for 16 seconds, verify unchanged Go lifecycle bytes and ready Settings, then require ordinary confirmed Quit. Synthetic provider only; no native picker, lost write, Force Quit, tunnel, installed-profile or descendant-cleanup qualification",
  readDiscard:
    "Explicit packaged --reopen --read-discard: normal configure add-workspace -> guide-folder -> list-workspace with independent Computer/Chat journal observations and exact canary listing, fixture chatgpt.verify readiness, Go read-preview metadata, duplicate prepare, exact Discard/cancel/ACK, duplicate discard without writes, known Quit, original handoff consumed by one same-profile/package successor; requires production handoff support for acknowledged never-reserved NOT_DISPATCHED history",
  editSnapshot:
    "Explicit packaged --reopen --read-discard --edit-snapshot: existing disposable UTF-8 canary, normal configuration write grant/Verify, preload Prepare, independently read raw bytes/count/SHA-256, retained root/profile/current generation and unchanged Chat/participants, exact Cancel, restore read grant/Verify, then the original read-discard journey",
  editSnapshotLimits: snapshotLimits,
  readDiscardLimits: [
    "Settings replies do not instrument executor origin. Source-only self-tests and a package built from ff2d84d4d2fb85bfc2fe9696696c0a90ddb1162e can still exercise TypeScript listings; Go acceptance requires Lead's new integrated package and exact production-source mapping of all three Settings commands to the Go owner executor",
    "Settings approval revision/expiry may advance while generation and approval semantics stay fixed. Retained participant map and Chat journal prove no retained admission/ChatTurn change; no independent transient execution/admission counter exists",
    "Synthetic .ssh directory and .env file exercise built-in listing exclusions only; custom owner exclusions and direct denied reads are not exercised",
    "Root identity measurement, Git metadata discovery and configuration remain explicitly temporary TypeScript boundaries",
    "Preview exposes path/byte count/UTF-16 context character count, not text or body SHA; no body integrity hash claim",
    "Fixture page readiness is not production model/account-scope qualification, provider Send, or a live authenticated account",
    "Disposable private roots and hidden window observations are not hermetic containment of every native/OS path",
    "Denied/revoked read, result persistence, install and full migration acceptance remain unwitnessed",
  ],
  isolation:
    "Existing E2E root/proof/app-data guard; new HOME/AppData, private per-user TMPDIR, hidden windows and fixture tunnel client. Read-discard mode verifies a synthetic workspace and fixture readiness only; no real provider/account verification",
  missingWitnesses: [
    "Normal Go read bytes/hash and classified Go denial: prepare-readonly-task requires ChatGPT readiness and Computer verification; Settings executor origin requires exact integrated package production-source review",
    "Revoked old Go admission/no TS fallback: removing workspace is guarded before Go admission in normal preview; the normal configuration API does not expose the old admission or classified Go outcome",
    "No source-only claim of native execution, live provider/model, installed app, OS dialog/focus, or full migration acceptance",
  ],
});

function selection(args) {
  const result = {
    mode: "--check",
    reopen: false,
    readDiscard: false,
    editSnapshot: false,
    windowCloseReopen: false,
    settingsIdleDelay: false,
    dependencyRoot: path.join(root, "node_modules"),
  };
  const options = new Map([
    ["--candidate-root", "candidateRoot"],
    ["--packaged", "packaged"],
    ["--artifact-metadata", "artifactMetadata"],
    ["--artifact-sha", "artifactSHA"],
    ["--source-sha", "sourceSHA"],
    ["--build-id", "buildId"],
    ["--dependency-root", "dependencyRoot"],
  ]);
  const seen = new Set();
  for (let index = 0; index < args.length; index++) {
    const argument = args[index];
    if (argument === "--window-close-reopen") {
      assert.equal(
        seen.has("windowCloseReopen"),
        false,
        "WINDOW_REOPEN_REPEATED",
      );
      seen.add("windowCloseReopen");
      result.windowCloseReopen = true;
      continue;
    }
    if (argument === "--settings-idle-delay") {
      assert.equal(
        seen.has("settingsIdleDelay"),
        false,
        "SETTINGS_IDLE_DELAY_REPEATED",
      );
      seen.add("settingsIdleDelay");
      result.settingsIdleDelay = true;
      continue;
    }
    if (argument === "--edit-snapshot") {
      assert.equal(seen.has("editSnapshot"), false, "EDIT_SNAPSHOT_REPEATED");
      seen.add("editSnapshot");
      result.editSnapshot = true;
      continue;
    }
    if (argument === "--read-discard") {
      assert.equal(seen.has("readDiscard"), false, "READ_DISCARD_REPEATED");
      seen.add("readDiscard");
      result.readDiscard = true;
      continue;
    }
    if (argument === "--reopen") {
      assert.equal(seen.has("reopen"), false, "REOPEN_REPEATED");
      seen.add("reopen");
      result.reopen = true;
      continue;
    }
    if (["--check", "--run-native"].includes(argument)) {
      assert.equal(seen.has("mode"), false, "MODE_REPEATED");
      seen.add("mode");
      result.mode = argument;
      continue;
    }
    const key = options.get(argument);
    assert.ok(key && !seen.has(key), "OPTION_UNKNOWN_OR_REPEATED");
    seen.add(key);
    const value = args[++index];
    assert.ok(value && !value.startsWith("--"), "OPTION_VALUE_MISSING");
    result[key] = value;
  }
  assert.ok(hex40.test(result.sourceSHA ?? ""), "SOURCE_PIN_REQUIRED");
  assert.ok(hex64.test(result.buildId ?? ""), "BUILD_PIN_REQUIRED");
  assert.equal(
    Boolean(result.candidateRoot) !== Boolean(result.packaged),
    true,
    "SELECT_ONE_ARTIFACT",
  );
  if (result.windowCloseReopen)
    assert.equal(
      Boolean(
        result.reopen ||
        result.settingsIdleDelay ||
        result.readDiscard ||
        result.editSnapshot,
      ),
      false,
      "WINDOW_REOPEN_EXCLUDES_OTHER_JOURNEYS",
    );

  if (result.packaged) {
    assert.ok(
      result.artifactMetadata && hex64.test(result.artifactSHA ?? ""),
      "PACKAGE_PINS_REQUIRED",
    );
  } else {
    assert.equal(result.reopen, false, "REOPEN_REQUIRES_PACKAGE");
    assert.equal(result.artifactMetadata, undefined, "PACKAGE_OPTION_WITH_DEV");
    assert.equal(result.artifactSHA, undefined, "PACKAGE_OPTION_WITH_DEV");
  }

  if (result.settingsIdleDelay) {
    assert.ok(
      result.packaged && result.reopen,
      "SETTINGS_IDLE_DELAY_REQUIRES_PACKAGED_REOPEN",
    );
    assert.equal(
      result.readDiscard || result.editSnapshot,
      false,
      "SETTINGS_IDLE_DELAY_EXCLUDES_OTHER_JOURNEYS",
    );
  }

  if (result.editSnapshot) {
    assert.equal(
      Boolean(result.packaged),
      true,
      "EDIT_SNAPSHOT_REQUIRES_PACKAGE",
    );
    assert.equal(result.reopen, true, "EDIT_SNAPSHOT_REQUIRES_REOPEN");
    assert.equal(
      result.readDiscard,
      true,
      "EDIT_SNAPSHOT_REQUIRES_READ_DISCARD",
    );
  }
  if (result.readDiscard) {
    assert.equal(
      Boolean(result.packaged),
      true,
      "READ_DISCARD_REQUIRES_PACKAGE",
    );
    assert.equal(result.reopen, true, "READ_DISCARD_REQUIRES_REOPEN");
  }
  for (const key of [
    "candidateRoot",
    "packaged",
    "artifactMetadata",
    "dependencyRoot",
  ]) {
    if (result[key] !== undefined)
      assert.ok(
        path.isAbsolute(result[key]) &&
          path.resolve(result[key]) === result[key],
        "ABSOLUTE_CANONICAL_PATH_REQUIRED",
      );
  }
  return result;
}

async function regular(file, maximum = 32 * 1024 * 1024) {
  const fd = await fs.open(
    file,
    fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK,
  );
  try {
    const before = await fd.stat({ bigint: true });
    assert.ok(
      before.isFile() && before.nlink === 1n && before.size <= BigInt(maximum),
      "WITNESS_NOT_BOUNDED_REGULAR",
    );
    const bytes = await fd.readFile();
    const after = await fd.stat({ bigint: true });
    for (const key of [
      "dev",
      "ino",
      "size",
      "mode",
      "mtimeNs",
      "ctimeNs",
      "nlink",
    ])
      assert.equal(after[key], before[key], "WITNESS_CHANGED_DURING_READ");
    assert.equal(BigInt(bytes.length), before.size);
    return bytes;
  } finally {
    await fd.close();
  }
}
async function document(file, maximum) {
  const bytes = await regular(file, maximum);
  return { value: JSON.parse(bytes.toString("utf8")), sha256: hash(bytes) };
}
function pins(identity, selected) {
  assert.equal(identity.sourceDirty, false, "DIRTY_ARTIFACT");
  assert.equal(
    identity.sourceCommit,
    selected.sourceSHA,
    "SOURCE_PIN_MISMATCH",
  );
  assert.equal(identity.buildId, selected.buildId, "BUILD_PIN_MISMATCH");
}
async function attest(selected) {
  const appRoot = selected.packaged
    ? path.join(selected.packaged, "Contents/Resources/app")
    : selected.candidateRoot;
  assert.equal(await fs.realpath(appRoot), appRoot, "ARTIFACT_REDIRECTED");
  const identity = assertBuildIdentity(
    (await document(path.join(appRoot, "build-identity.json"), 8192)).value,
  );
  pins(identity, selected);
  const manifest = await document(path.join(appRoot, "build-manifest.json"));
  const build = manifest.value;
  assert.equal(build.schema, 4, "COMPILED_GO_CORE_REQUIRED");
  assert.equal(build.dirty, false);
  assert.equal(build.inputExact, true);
  assert.equal(build.sourceMode, "head-exact");
  assert.equal(build.sourceCommit, identity.sourceCommit);
  assert.equal(build.sourceTreeDigest, identity.sourceTreeDigest);
  assert.equal(build.buildId, identity.buildId);
  assert.deepEqual(
    build.entries,
    [...BUILD_ENTRIES, ...GO_CORE_ENTRIES].sort(),
  );
  await verifyBuildEntries(appRoot, build.entrySha256, build.entries);
  const ledger = await verifyInputManifest(appRoot, build);
  assert.ok(
    ledger.some(
      (entry) =>
        entry.kind === "source" &&
        entry.path === "apps/desktop/boot/run.ts" &&
        entry.exact === true,
    ),
    "NORMAL_MAIN_INPUT_MISSING",
  );
  await verifyGoCoreArtifact(appRoot, build.core, identity);
  // The independent manifest declaration is compiled into normal main. This
  // check is supporting evidence; the Go-created snapshot below proves use.
  const main = (await regular(path.join(appRoot, "main.cjs"))).toString("utf8");
  assert.ok(
    main.includes(build.core.binary.sha256),
    "COMPILED_CORE_DECLARATION_MISSING",
  );
  let artifact = null;
  if (selected.packaged) {
    assert.equal(await fs.realpath(selected.packaged), selected.packaged);
    artifact = await document(selected.artifactMetadata, 8192);
    assert.equal(artifact.value.schema, 7);
    assert.equal(artifact.value.treeDigestVersion, TREE_DIGEST_VERSION);
    pins(artifact.value, selected);
    assert.equal(artifact.value.sourceTreeDigest, identity.sourceTreeDigest);
    assert.equal(artifact.value.artifactPath, selected.packaged);
    assert.equal(artifact.value.artifactSha256, selected.artifactSHA);
    assert.equal(
      await treeDigest(selected.packaged),
      selected.artifactSHA,
      "PACKAGE_HASH_MISMATCH",
    );
    // This authenticates the selected sealed package, not a new package gate.
    // It does not spawn verify-package's native helper or signing probes.
  } else {
    const source = sourceIdentity(root);
    assert.equal(source.dirty, false, "DEV_SOURCE_NOT_EXACT");
    assert.equal(source.commit, selected.sourceSHA, "DEV_SOURCE_PIN_MISMATCH");
    assert.equal(source.treeDigest, identity.sourceTreeDigest);
  }
  let editSnapshotInputs;
  if (selected.editSnapshot) {
    editSnapshotInputs = [
      "apps/desktop/boot/run.ts",
      "apps/desktop/configuration/computer/folder.ts",
      "apps/desktop/core/host.ts",
      "apps/desktop/core/bridges.ts",
      "apps/desktop/core/session.ts",
      "apps/desktop/core/authority.ts",
      "apps/desktop/bridge/computer/settings.ts",
      "apps/desktop/configuration/product.ts",
    ].map((inputPath) => {
      const input = ledger.find(
        (entry) => entry.kind === "source" && entry.path === inputPath,
      );
      assert.ok(
        input?.exact === true,
        `EDIT_SNAPSHOT_SOURCE_CONTRACT_MISSING:${inputPath}`,
      );
      return input;
    });
  }
  return {
    ...(selected.editSnapshot ? { editSnapshotInputs } : {}),
    appRoot,
    identity,
    core: build.core,
    manifestSHA: manifest.sha256,
    mainSHA: build.entrySha256["main.cjs"],
    inputLedgerSHA: build.inputLedgerSha256,
    artifactMetadataSHA: artifact?.sha256 ?? null,
    artifactSHA: selected.artifactSHA ?? null,
  };
}

function zeroAuthority(profile, access, computerId) {
  assert.deepEqual(Object.keys(profile).sort(), [
    "computerId",
    "profileId",
    "schema",
  ]);
  assert.match(profile.schema, /^farol-native-profile\/[12]$/u);
  assert.match(profile.profileId, /^[a-f0-9-]{36}$/u);
  assert.equal(profile.computerId, computerId);
  assert.deepEqual(Object.keys(access).sort(), [
    "approval",
    "computerId",
    "generation",
    "ownerId",
    "participants",
    "profileId",
    "revision",
    "schema",
    "seenApproval",
  ]);
  assert.equal(access.schema, 1);
  assert.equal(access.profileId, profile.profileId);
  assert.equal(access.ownerId, "owner-desktop");
  assert.equal(access.computerId, computerId);
  assert.deepEqual(access.participants, {}, "FRESH_PROFILE_HAS_ADMISSION");
  if (access.approval === null) {
    assert.equal(access.revision, "0", "UNEXPECTED_AUTHORITY_PUBLICATION");
    assert.equal(access.generation, "0");
    assert.equal(access.seenApproval, false);
    return;
  }
  // Optional-workspace Setup deliberately publishes connection consent even
  // before a folder is selected. An empty publication is not file/command
  // authority: verify all capabilities and roots independently, never accept
  // arbitrary approval merely because its workspace array happens to be empty.
  for (const value of [access.revision, access.generation]) {
    assert.equal(typeof value, "string");
    assert.equal(/^[1-9][0-9]{0,19}$/u.exec(value)?.[0], value);
    assert.ok(BigInt(value) <= 18446744073709551615n);
  }
  assert.equal(access.seenApproval, true);
  const approval = access.approval;
  assert.deepEqual(
    Object.keys(approval).sort(),
    [
      "ownerId",
      "computerId",
      "generation",
      "workspaces",
      "excludedPaths",
      "capabilities",
      "network",
      "commands",
      "expiresAt",
      ...(Object.hasOwn(approval, "filePolicy") ? ["filePolicy"] : []),
    ].sort(),
  );
  assert.equal(approval.ownerId, access.ownerId);
  assert.equal(approval.computerId, computerId);
  assert.equal(approval.generation, access.generation);
  assert.deepEqual(approval.workspaces, []);
  assert.deepEqual(approval.excludedPaths, []);
  assert.ok(
    approval.capabilities === null ||
      (Array.isArray(approval.capabilities) &&
        approval.capabilities.length === 0),
    "EMPTY_CONSENT_HAS_CAPABILITIES",
  );
  assert.equal(approval.network, "none");
  assert.equal(approval.commands, "none");
  assert.ok(Number.isSafeInteger(approval.expiresAt) && approval.expiresAt > 0);
  if (Object.hasOwn(approval, "filePolicy"))
    assert.equal(approval.filePolicy, "approved-roots-v1");
}
function zeroSends(ledger) {
  assert.equal(ledger.attemptedSends, 0, "STARTUP_ATTEMPTED_SEND");
  assert.equal(ledger.acceptedSends, 0, "STARTUP_ACCEPTED_SEND");
  assert.deepEqual(ledger.ledger, []);
  assert.deepEqual(ledger.turns, []);
}
function cleanLaunchClosure(cleanup) {
  assert.equal(cleanup.launchResolved, true, "LAUNCH_OUTCOME_UNKNOWN");
  assert.equal(cleanup.closeRequested, true, "CLOSE_NOT_REQUESTED");
  assert.equal(cleanup.exitObserved, true, "CHILD_TERMINAL_UNKNOWN");
  assert.equal(cleanup.exitCode, 0, "CHILD_EXIT_FAILED");
  assert.equal(cleanup.signal, null, "CHILD_SIGNAL_DEATH");
  assert.equal(cleanup.drained, true, "GO_OR_OTHER_CHILD_DRAIN_UNCONFIRMED");
  assert.equal(cleanup.runMarkerRemoved, true, "RUN_MARKER_RETAINED");
}
function cleanClosure(cleanup) {
  cleanLaunchClosure(cleanup);
  assert.equal(cleanup.siteClosed, true, "FIXTURE_CLOSE_UNKNOWN");
}

function statusAfterObservedQuit(launch) {
  return launch.journeyError === undefined
    ? "confirmed-clean-quit"
    : "failed-or-unknown";
}

function assertProfileDisposalEligible(report, expectedLaunches) {
  for (const receipt of report.launches) {
    cleanLaunchClosure(receipt.cleanup);
    assert.equal(
      receipt.status,
      "confirmed-clean-quit",
      "LIFECYCLE_EVIDENCE_UNCONFIRMED",
    );
    assert.equal(
      receipt.journeyError,
      undefined,
      "JOURNEY_FAILURE_RETAINS_PROFILE",
    );
    assert.ok(receipt.desktopIdentity, "DESKTOP_IDENTITY_UNCONFIRMED");
  }
  assert.equal(
    report.launches.length,
    expectedLaunches,
    "LAUNCH_SEQUENCE_INCOMPLETE",
  );
  cleanClosure(report.cleanup);
  assert.equal(report.cleanup.ledgerError, undefined);
  assert.equal(report.scenarioPassed, true, "SCENARIO_FAILURE_RETAINS_PROFILE");
}

function retainedSettings(current, previous) {
  for (const key of ["computerId", "name", "generation"])
    assert.equal(
      current.computer[key],
      previous.computer[key],
      "REOPEN_COMPUTER_CHANGED",
    );
  assert.deepEqual(current.computer.workspaces, []);
  assert.equal(current.setup.computer.verified, null);
  assert.equal(current.setup.chatgpt.verified, null);
}

async function physicalDirectory(directory) {
  assert.equal(await fs.realpath(directory), directory, "GO_ROOT_REDIRECTED");
  const stat = await fs.lstat(directory, { bigint: true });
  assert.ok(stat.isDirectory(), "GO_ROOT_NOT_DIRECTORY");
  assert.equal(stat.mode & 0o777n, 0o700n, "GO_ROOT_NOT_PRIVATE");
  assert.equal(stat.uid, BigInt(process.getuid()), "GO_ROOT_NOT_OWNED");
  return {
    path: directory,
    Device: stat.dev.toString(),
    Inode: stat.ino.toString(),
    OwnerUID: stat.uid.toString(),
  };
}

function journalWitness(journal, profileId, physical, previous, retired) {
  assert.equal(journal.version, 3, "JOURNAL_VERSION_UNKNOWN");
  assert.equal(journal.scope?.ProfileID, profileId, "JOURNAL_PROFILE_CHANGED");
  const generation = journal.scope?.BackendGeneration;
  assert.ok(
    typeof generation === "string" && generation.length > 0,
    "BACKEND_GENERATION_UNKNOWN",
  );
  for (const key of ["Device", "Inode", "OwnerUID"]) {
    assert.ok(
      Number.isSafeInteger(journal.root?.[key]),
      "JOURNAL_ROOT_PRECISION_UNKNOWN",
    );
    assert.equal(
      String(journal.root[key]),
      physical[key],
      "JOURNAL_PHYSICAL_ROOT_CHANGED",
    );
  }
  assert.deepEqual(journal.writes, [], "UNEXPECTED_CHAT_JOURNAL_WRITES");
  assert.deepEqual(
    journal.incarnations,
    previous ? [...previous.incarnations, generation] : [generation],
    "BACKEND_HISTORY_CHANGED",
  );
  if (previous)
    assert.notEqual(
      generation,
      previous.scope.BackendGeneration,
      "BACKEND_GENERATION_REUSED",
    );
  if (retired) {
    assert.deepEqual(
      journal.retirement?.Scope,
      journal.scope,
      "RETIREMENT_SCOPE_UNKNOWN",
    );
    assert.deepEqual(
      journal.retirement?.Root,
      journal.root,
      "RETIREMENT_ROOT_UNKNOWN",
    );
    assert.equal(journal.retirement?.PreviousRevision, 0);
    assert.equal(journal.retirement?.Revision, 1);
    assert.deepEqual(journal.retirement?.Turns, [], "RETIREMENT_NOT_EMPTY");
  } else
    assert.equal(journal.retirement, null, "READY_JOURNAL_ALREADY_RETIRED");
}

function handoffWitness(record, scope, buildId, previous) {
  assert.equal(record.Version, 1, "HANDOFF_VERSION_UNKNOWN");
  assert.equal(record.Origin, "LIVE_OWNER_CALLBACK", "HANDOFF_ORIGIN_UNKNOWN");
  assert.equal(
    record.Stage,
    previous ? "SUCCESSOR_CONSUMED" : "CHILD_TERMINATED",
    "HANDOFF_STAGE_UNCONFIRMED",
  );
  const binding = record.Publication?.Binding;
  assert.equal(binding?.ProfileID, scope.ProfileID, "HANDOFF_PROFILE_CHANGED");
  assert.equal(binding?.BuildID, buildId, "HANDOFF_BUILD_CHANGED");
  assert.deepEqual(
    record.ACK?.Publication,
    record.Publication,
    "HANDOFF_ACK_UNKNOWN",
  );
  assert.deepEqual(
    record.Terminal?.Publication,
    record.Publication,
    "HANDOFF_TERMINAL_UNKNOWN",
  );
  assert.equal(record.Terminal?.Kind, "NORMAL_EXIT");
  assert.equal(record.Terminal?.StopMode, "GRACEFUL_STOP");
  assert.equal(record.Terminal?.ExitCode, 0);
  assert.equal(record.Terminal?.Signal, "");
  if (previous) {
    assert.deepEqual(
      record.Publication,
      previous.Publication,
      "HANDOFF_PREDECESSOR_CHANGED",
    );
    assert.equal(
      record.Consumption?.PreviousHostDrainConfirmed,
      true,
      "HANDOFF_HOST_DRAIN_UNKNOWN",
    );
    assert.deepEqual(
      record.Consumption?.Next,
      scope,
      "HANDOFF_SUCCESSOR_CHANGED",
    );
    const next = record.Consumption?.NextBinding;
    assert.equal(next?.BackendGeneration, scope.BackendGeneration);
    for (const key of ["ProfileID", "BuildID", "ParentRoot", "ChatRoot"])
      assert.deepEqual(
        next?.[key],
        binding[key],
        "HANDOFF_SUCCESSOR_BINDING_CHANGED",
      );
    for (const key of ["HostLifetimeID", "ChildLaunchID"]) {
      assert.ok(
        typeof next?.[key] === "string" && next[key].length > 0,
        "HANDOFF_LIFETIME_UNKNOWN",
      );
      assert.notEqual(next[key], binding[key], "HANDOFF_LIFETIME_REUSED");
    }
  } else {
    assert.equal(
      binding.BackendGeneration,
      scope.BackendGeneration,
      "HANDOFF_BACKEND_CHANGED",
    );
    assert.equal(record.Consumption, null, "TERMINAL_HANDOFF_ALREADY_CONSUMED");
  }
}

function permitCleanReopen(launch, fresh = false) {
  assert.equal(
    launch.status,
    "confirmed-clean-quit",
    "FIRST_JOURNEY_NOT_CONFIRMED",
  );
  cleanLaunchClosure(launch.cleanup);
  assert.ok(
    launch.quitReceipt &&
      launch.retiredJournal &&
      (fresh || launch.terminalHandoff),
    "FIRST_TERMINAL_EVIDENCE_MISSING",
  );
}
function permitReopen(launch, fresh = false) {
  permitCleanReopen(launch, fresh);
  zeroSends(launch.terminalLedger);
}

function freshChatRootPath(parent, context) {
  assert.ok(
    context &&
      typeof context.backendGeneration === "string" &&
      context.backendGeneration.length > 0,
    "FRESH_GENERATION_UNKNOWN",
  );
  return path.join(parent, `fresh-${hash(context.backendGeneration)}`, "chat");
}

function quitWitness(quit, marker, previous) {
  assert.equal(quit.schema, 1);
  assert.equal(quit.drained, true);
  assert.deepEqual(quit.unconfirmed, []);
  assert.ok(Number.isFinite(Date.parse(quit.at)), "QUIT_TIMESTAMP_UNKNOWN");
  assert.equal(
    new Date(quit.at).toISOString(),
    quit.at,
    "QUIT_TIMESTAMP_NOT_CANONICAL",
  );
  assert.ok(
    Date.parse(quit.at) >= Date.parse(marker.startedAt),
    "STALE_QUIT_RECEIPT",
  );
  if (previous)
    assert.ok(
      Date.parse(quit.at) > Date.parse(previous.at),
      "REOPEN_QUIT_RECEIPT_NOT_NEW",
    );
}
async function bounded(promise, ms, code) {
  let timer;
  try {
    return await Promise.race([
      promise,
      new Promise((_, reject) => {
        timer = setTimeout(() => reject(new Error(code)), ms);
      }),
    ]);
  } finally {
    clearTimeout(timer);
  }
}
async function ready(window, active, observe) {
  await window
    .locator(".desktop")
    .waitFor({ state: "visible", timeout: 15000 });
  for (let attempt = 0; attempt < 100; attempt++) {
    active();
    const value = await bounded(
      window.evaluate(() => window.farol.bootstrap()),
      3000,
      "BOOTSTRAP_READ_UNKNOWN",
    );
    observe?.({
      runtimeState: value.runtimeState,
      configurationStatus: value.configuration.status,
    });
    if (
      value.runtimeState === "ready" &&
      value.configuration.status === "ready"
    )
      return value;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw new Error("NORMAL_GO_STARTUP_NOT_READY");
}
function unconfigured(bootstrap) {
  assert.equal(bootstrap.runtimeState, "ready");
  assert.equal(bootstrap.configuration.status, "ready");
  const settings = bootstrap.configuration.settings;
  assert.deepEqual(settings.computer.workspaces, []);
  assert.equal(settings.setup.computer.verified, null);
  assert.equal(settings.setup.chatgpt.verified, null);
  return settings;
}

async function native(selected, inputs, report, save) {
  assert.equal(process.platform, "darwin", "DARWIN_NATIVE_LANE_REQUIRED");
  // The basic packaged restart uses the current independent fresh-session
  // contract. Legacy handoff witnesses retain their original strict behavior.
  const freshReopen =
    selected.reopen && !selected.readDiscard && !selected.settingsIdleDelay;
  const freshContext = freshReopen || selected.windowCloseReopen;
  // Explicit dependency location uses installed bytes; never install or link.
  assert.equal(
    await fs.realpath(selected.dependencyRoot),
    selected.dependencyRoot,
  );
  const playwrightDirectory = path.join(
    selected.dependencyRoot,
    "playwright-core",
  );
  const playwright = await document(
    path.join(playwrightDirectory, "package.json"),
  );
  assert.equal(
    playwright.value.version,
    "1.63.0",
    "PLAYWRIGHT_VERSION_MISMATCH",
  );
  const require = createRequire(import.meta.url);
  const { _electron: electron } = require(playwrightDirectory);
  const executable = selected.packaged
    ? path.join(
        selected.packaged,
        `Contents/MacOS/${harnessDesktopIdentity("preview", "/").applicationName}`,
      )
    : path.join(
        selected.dependencyRoot,
        "electron/dist/Electron.app/Contents/MacOS/Electron",
      );
  if (!selected.packaged)
    assertRuntimeObservation(
      await observeElectronRuntime(
        path.join(selected.dependencyRoot, "electron"),
      ),
      ELECTRON_RUNTIME,
    );
  // Reuse an existing guard-owned root name; new prefixes require a production
  // isolation change and are deliberately outside this harness's scope.
  const temp = await fs.realpath(os.tmpdir());
  assert.match(
    temp,
    /^\/private\/var\/folders\/[^/]+\/[^/]+\/T$/u,
    "PRIVATE_MACOS_TEMP_REQUIRED_NO_FALLBACK",
  );
  const temporary = await fs.realpath(
    await fs.mkdtemp(path.join(temp, "farol-dev-onboarding-startup-")),
  );
  await fs.chmod(temporary, 0o700);
  report.temporary = temporary;
  report.cleanup = {
    launchAttempted: false,
    launchResolved: false,
    closeRequested: false,
    siteClosed: false,
    temporaryRemoved: false,
  };
  const home = path.join(temporary, "home");
  const appData = path.join(temporary, "app-data");
  // Match the existing Dev harness: keep native socket roots in the private
  // per-user macOS temp directory. A nested TMPDIR exceeds AF_UNIX limits;
  // /private/tmp is refused by Go's writable-ancestor policy.
  for (const directory of [home, appData])
    await fs.mkdir(directory, { mode: 0o700 });
  const hasWorkspace = selected.readDiscard;
  let workspaceRoot, workspacePhysical;
  if (hasWorkspace) {
    workspaceRoot = path.join(temporary, "read-workspace");
    await fs.mkdir(workspaceRoot, { mode: 0o700 });
    workspacePhysical = await physicalDirectory(workspaceRoot);
    await fs.writeFile(
      path.join(workspaceRoot, readCanary.relativePath),
      readCanary.text,
      { mode: 0o600, flag: "wx" },
    );
    // Synthetic names only, inside this scenario's already guarded disposable
    // workspace. Built-in exclusions preserve the existing empty owner
    // exclusion list and the unchanged read-preview selection/journey.
    await fs.mkdir(
      path.join(workspaceRoot, settingsExcludedCanaries.directory),
      { mode: 0o700 },
    );
    for (const relative of [
      settingsExcludedCanaries.file,
      path.join(
        settingsExcludedCanaries.directory,
        settingsExcludedCanaries.child,
      ),
    ])
      await fs.writeFile(
        path.join(workspaceRoot, relative),
        settingsExcludedCanaries.text,
        {
          mode: 0o600,
          flag: "wx",
        },
      );
    assert.equal(
      (
        await regular(path.join(workspaceRoot, readCanary.relativePath))
      ).toString("utf8"),
      readCanary.text,
    );
    report.readDiscard = {
      workspaceRoot,
      workspacePhysical,
      limits: contract.readDiscardLimits,
    };
  }
  const proof = randomUUID();
  await fs.writeFile(path.join(temporary, ".farol-e2e-root"), proof, {
    mode: 0o600,
    flag: "wx",
  });
  const tunnelClient = path.join(temporary, "tunnel-client.cjs");
  await fs.writeFile(
    tunnelClient,
    `#!${process.execPath}\n${await fs.readFile(new URL("./tunnel-client.fixture.cjs", import.meta.url), "utf8")}`,
    { mode: 0o700, flag: "wx" },
  );
  let site;

  let application;
  let child;
  let exited;
  let stateRoot;
  let abort;
  let launch;
  const cancel = () => {
    abort = "HARNESS_CANCELLED";
  };
  const active = () => {
    if (abort) throw new Error(abort);
  };
  process.on("SIGINT", cancel);
  process.on("SIGTERM", cancel);
  const capture = async (label, computerId) => {
    const profile = await document(
      path.join(stateRoot, "go-core/profile.json"),
      4096,
    );
    const access = await document(
      path.join(stateRoot, "go-core/computer/computer-access.json"),
      1024 * 1024,
    );
    // Preserve the original observations even when a following assertion fails.
    report.snapshots.push({ launch: launch.ordinal, label, profile, access });
    await save();
    if (selected.readDiscard && report.readDiscard.binding) {
      assert.equal(computerId, report.readDiscard.settings.computer.computerId);
      readAccessWitness(
        profile.value,
        access.value,
        report.readDiscard.settings,
        report.readDiscard.binding,
      );
      if (launch.ordinal === 1 && report.readDiscard.access)
        assert.deepEqual(
          access,
          report.readDiscard.access,
          "READ_ACCESS_CHANGED_AFTER_PREVIEW",
        );
      if (!report.readDiscard.access) report.readDiscard.access = access;
      if (launch.ordinal === 2)
        assert.deepEqual(
          access.value.participants,
          report.readDiscard.access.value.participants,
          "READ_REOPEN_PARTICIPANTS_CHANGED",
        );
    } else zeroAuthority(profile.value, access.value, computerId);

    zeroSends(site.driver.snapshot());
    await save();
  };
  const captureJournal = async (label, previous, retired = false) => {
    const coreRoot = await physicalDirectory(path.join(stateRoot, "go-core"));
    const chatParent = path.join(coreRoot.path, "chat");
    const chatRoot = await physicalDirectory(
      freshContext
        ? freshChatRootPath(chatParent, launch.historyContext)
        : chatParent,
    );
    if (report.launches[0].physical) {
      assert.deepEqual(
        coreRoot,
        report.launches[0].physical.coreRoot,
        "REOPEN_PHYSICAL_ROOT_CHANGED",
      );
      if (!freshReopen)
        assert.deepEqual(
          chatRoot,
          report.launches[0].physical.chatRoot,
          "REOPEN_PHYSICAL_ROOT_CHANGED",
        );
    }
    if (launch.physical)
      assert.deepEqual(
        { coreRoot, chatRoot },
        launch.physical,
        "CURRENT_PHYSICAL_ROOT_CHANGED",
      );
    launch.physical = { coreRoot, chatRoot };
    const profile = await document(
      path.join(coreRoot.path, "profile.json"),
      4096,
    );
    if (report.launches[0].goProfile)
      assert.deepEqual(
        profile,
        report.launches[0].goProfile,
        "REOPEN_GO_PROFILE_CHANGED",
      );
    launch.goProfile = profile;
    const journal = await document(
      path.join(chatRoot.path, "chat-lifecycle.json"),
      1024 * 1024,
    );
    report.journals.push({ launch: launch.ordinal, label, journal });
    await save();
    // These are independently read observations, never an origin authority or
    // permission to consume a claim. The production owner performs retirement.
    if (selected.readDiscard && launch.ordinal === 1 && launch.readPreview) {
      const binding = readJournalWitness(
        journal.value,
        launch.readyJournal.value,
        launch.readPreview,
        retired ? "retired" : launch.readDiscarded ? "discarded" : "preview",
        report.readDiscard.binding,
      );
      if (!report.readDiscard.binding) report.readDiscard.binding = binding;
    } else
      journalWitness(
        journal.value,
        profile.value.profileId,
        chatRoot,
        freshReopen ? undefined : previous,
        retired,
      );
    if (freshReopen && previous)
      assert.notEqual(
        journal.value.scope.BackendGeneration,
        previous.scope.BackendGeneration,
        "BACKEND_GENERATION_REUSED",
      );
    if (freshContext)
      assert.deepEqual(
        journal.value.scope,
        {
          ProfileID: launch.historyContext.profileId,
          BackendGeneration: launch.historyContext.backendGeneration,
        },
        "FRESH_CONTEXT_MISMATCH",
      );
    if (retired) {
      assert.ok(launch.readyJournal, "READY_JOURNAL_NOT_OBSERVED");
      assert.deepEqual(
        journal.value.scope,
        launch.readyJournal.value.scope,
        "QUIT_BACKEND_CHANGED",
      );
      launch.retiredJournal = journal;
    } else if (!launch.readPreview) launch.readyJournal = journal;
    await save();
    return journal;
  };
  const captureHandoff = async (previous) => {
    const directory = launch.physical.chatRoot.path;
    const names = await fs.readdir(directory);
    assert.equal(
      names.includes("chat-handoff.unknown"),
      false,
      "HANDOFF_UNKNOWN_FENCE",
    );
    const attempts = names
      .filter((name) => /^chat-handoff-\d{4}\.attempt$/u.test(name))
      .sort();
    assert.ok(
      attempts.length > 0 && attempts.length <= 1024,
      "HANDOFF_HISTORY_UNKNOWN",
    );
    const commits = names
      .filter((name) => /^chat-handoff-\d{4}\.commit$/u.test(name))
      .sort();
    assert.deepEqual(
      commits,
      attempts.map((name) => name.replace(".attempt", ".commit")),
      "HANDOFF_COMMIT_UNKNOWN",
    );
    attempts.forEach((name, index) =>
      assert.equal(
        name,
        `chat-handoff-${String(index + 1).padStart(4, "0")}.attempt`,
        "HANDOFF_HISTORY_GAP",
      ),
    );
    const name = attempts.at(-1);
    const evidence = await document(
      path.join(directory, name),
      1024 * 1024 + 32 * 1024,
    );
    evidence.file = name;
    report.handoffs.push({ launch: launch.ordinal, evidence });
    await save();
    const digest = (
      await regular(
        path.join(directory, name.replace(".attempt", ".commit")),
        64,
      )
    ).toString("utf8");
    assert.equal(digest, evidence.sha256, "HANDOFF_COMMIT_DIGEST_MISMATCH");
    // Persisted records are observations, never a live-owner retirement proof.
    handoffWitness(
      evidence.value,
      launch.readyJournal.value.scope,
      selected.buildId,
      previous?.value,
    );
    if (previous && selected.readDiscard)
      consumedReadHandoffWitness(evidence.value, previous.value);
    const binding = previous
      ? evidence.value.Consumption.NextBinding
      : evidence.value.Publication.Binding;
    for (const [key, physical] of [
      ["ParentRoot", launch.physical.coreRoot],
      ["ChatRoot", launch.physical.chatRoot],
    ])
      for (const field of ["Device", "Inode", "OwnerUID"])
        assert.equal(
          String(binding[key]?.[field]),
          physical[field],
          "HANDOFF_PHYSICAL_ROOT_CHANGED",
        );
    if (previous) launch.successorHandoff = evidence;
    else {
      assert.deepEqual(
        evidence.value.Receipt?.Write,
        launch.retiredJournal.value.retirement,
        "HANDOFF_RETIREMENT_CHANGED",
      );
      if (launch.successorHandoff)
        assert.deepEqual(
          binding,
          launch.successorHandoff.value.Consumption.NextBinding,
          "SECOND_TERMINAL_BINDING_CHANGED",
        );
      launch.terminalHandoff = evidence;
    }
    await save();
  };
  const close = async () => {
    assert.equal(
      launch.cleanup.closeRequested,
      false,
      "DUPLICATE_CLOSE_FORBIDDEN",
    );
    launch.cleanup.closeRequested = true;

    launch.status = "quit-requested";
    await save();
    try {
      assert.ok(child.kill("SIGINT"), "OWNED_QUIT_SIGNAL_FAILED");
      await bounded(exited, 15000, "ELECTRON_CLOSE_UNKNOWN");
      // The event listener stores the exact child's terminal before receipt IO.
      assert.equal(launch.cleanup.exitCode, 0, "CHILD_EXIT_FAILED");
      assert.equal(launch.cleanup.signal, null, "CHILD_SIGNAL_DEATH");
      const quit = await document(path.join(stateRoot, "last-quit.json"), 8192);
      launch.quitReceipt = quit;
      if (launch.ordinal === 1) report.quitReceipt = quit;

      quitWitness(
        quit.value,
        launch.runMarker.value,
        report.launches[launch.ordinal - 2]?.quitReceipt?.value,
      );
      launch.cleanup.drained = true;
      await assert.rejects(fs.lstat(path.join(stateRoot, "running.json")), {
        code: "ENOENT",
      });
      launch.cleanup.runMarkerRemoved = true;
      launch.terminalLedger = site.driver.snapshot();
      zeroSends(launch.terminalLedger);

      if (selected.reopen || selected.windowCloseReopen) {
        await captureJournal(
          "confirmed-quit",
          launch.ordinal === 2
            ? report.launches[0].readyJournal.value
            : undefined,
          true,
        );
        if (!freshContext) await captureHandoff();
      }
      cleanLaunchClosure(launch.cleanup);

      launch.status = statusAfterObservedQuit(launch);
    } catch (error) {
      launch.status = "failed-or-unknown";
      launch.error = String(error);
      throw error;
    } finally {
      await save();
    }
  };
  try {
    const { startControlledChatGptSite } =
      await import("./fixtures/chatgpt-controlled-site.mjs");
    site = await startControlledChatGptSite({
      conversationId: "startup-no-send-conversation",
      selection: {
        model: "Startup fixture",
        effort: "Light",
        connector: null,
      },
      turns: [
        {
          userId: "startup-user",
          replyId: "startup-reply",
          prompt: "No startup Send is authorized",
          segments: [
            { id: "startup-segment", text: "Unreleased startup canary" },
          ],
        },
      ],
    });
    report.fixture = {
      origin: site.origin,
      playwrightVersion: playwright.value.version,
    };
    const environment = {
      FAROL_E2E: "1",
      FAROL_E2E_APP_DATA: appData,
      FAROL_E2E_TEST_ROOT: temporary,
      FAROL_E2E_TEST_PROOF: proof,
      FAROL_E2E_TUNNEL_CLIENT: tunnelClient,
      FAROL_E2E_CHATGPT_URL: site.url,
      ...(hasWorkspace
        ? {
            FAROL_E2E_WORKSPACE_ROOT: workspaceRoot,
            FAROL_E2E_WORKSPACE_FILE: path.join(
              workspaceRoot,
              readCanary.relativePath,
            ),
          }
        : {}),
      ...(selected.packaged ? {} : { FAROL_ENVIRONMENT: "dev" }),
      HOME: home,
      TMPDIR: temp,
      PATH: "/usr/bin:/bin:/usr/sbin:/sbin",
      LANG: "en_US.UTF-8",
      LC_ALL: "en_US.UTF-8",
    };
    const start = async (ordinal) => {
      launch = {
        ordinal,
        status: "launch-attempted",
        artifact: inputs,
        windows: [],
        cleanup: {
          launchAttempted: false,
          launchResolved: false,
          closeRequested: false,
        },
      };
      report.launches.push(launch);
      // Retain the original fresh-only cleanup projection for existing readers.
      report.cleanup = launch.cleanup;
      launch.cleanup.launchAttempted = true;
      await save();
      active();
      application = await electron.launch({
        executablePath: executable,
        args: [
          ...(selected.packaged ? [] : [path.join(inputs.appRoot, "main.cjs")]),
          "--preview-window-mode=hidden",
        ],
        env: environment,
        timeout: 15000,
      });
      launch.cleanup.launchResolved = true;
      child = application.process();
      launch.pid = child.pid;
      const launched = launch;
      if (selected.settingsIdleDelay) {
        const diagnostics = browserFailureCollector();
        launched.browserFailures = diagnostics.failures;
        child.stderr.on("data", (chunk) => diagnostics.ingest(chunk));
      }
      exited = once(child, "exit");
      child.once("exit", (code, signal) => {
        launched.cleanup.exitObserved = true;
        launched.cleanup.exitCode = code;
        launched.cleanup.signal = signal;
      });
      // Observe terminal immediately; a rejection must not become unhandled.
      exited.catch(() => undefined);
      const window = await application.firstWindow({ timeout: 15000 });
      const bootstrap = await ready(window, active);
      if (freshContext) launch.historyContext = bootstrap.chatHistoryContext;
      const settings =
        hasWorkspace && ordinal === 2
          ? bootstrap.configuration.settings
          : unconfigured(bootstrap);
      const paths = await bounded(
        application.evaluate(({ app }) => ({
          name: app.getName(),
          userData: app.getPath("userData"),
          sessionData: app.getPath("sessionData"),
        })),
        3000,
        "PROFILE_PROJECTION_UNKNOWN",
      );
      assert.equal(
        path.dirname(paths.userData),
        appData,
        "PROFILE_ESCAPED_DISPOSABLE_APP_DATA",
      );
      assert.equal(paths.sessionData, paths.userData);

      assert.equal(
        paths.name,
        harnessDesktopIdentity(selected.packaged ? "preview" : "dev", "/")
          .applicationName,
      );
      assert.equal(
        bootstrap.environment,
        selected.packaged ? "preview" : "dev",
      );
      assert.equal(
        bootstrap.applicationId,
        selected.packaged
          ? harnessDesktopIdentity("preview", "/").applicationId
          : harnessDesktopIdentity("dev", "/").applicationId,
      );
      stateRoot = path.join(paths.userData, "farol-state");
      launch.profile = paths;
      if (launch.ordinal === 2)
        assert.deepEqual(
          paths,
          report.launches[0].profile,
          "REOPEN_PROFILE_CHANGED",
        );
      else report.profile = paths;
      launch.runMarker = await document(
        path.join(stateRoot, "running.json"),
        4096,
      );
      assert.equal(launch.runMarker.value.schema, 1);
      const nativeExecutableBefore = selected.packaged
        ? nativeExecutableWitness(launch.runMarker.value.pid)
        : undefined;
      const desktop = await bounded(
        application.evaluate(() => ({
          pid: process.pid,
          ppid: process.ppid,
          executable: process.execPath,
        })),
        3000,
        "DESKTOP_IDENTITY_UNKNOWN",
      );
      launch.desktopIdentity = qualifyDesktopMain({
        packaged: Boolean(selected.packaged),
        guardianPid: child.pid,
        marker: launch.runMarker.value,
        desktop,
        children: selected.packaged ? readOwnedChildProcesses(child.pid) : [],
        expectedExecutable: selected.packaged
          ? path.join(
              selected.packaged,
              "Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron",
            )
          : undefined,
        nativeExecutable: selected.packaged
          ? nativeExecutableWitness(desktop.pid)
          : undefined,
        nativeExecutableBefore,
      });
      assert.ok(
        Number.isFinite(Date.parse(launch.runMarker.value.startedAt)),
        "RUN_MARKER_TIME_UNKNOWN",
      );
      const hidden = async () => {
        const windows = await bounded(
          application.evaluate(({ BrowserWindow }) =>
            BrowserWindow.getAllWindows().map((value) => ({
              visible: value.isVisible(),
              focused: value.isFocused(),
            })),
          ),
          3000,
          "WINDOW_PROJECTION_UNKNOWN",
        );
        assert.ok(windows.length > 0);
        assert.ok(
          windows.every((value) => !value.visible && !value.focused),
          "TEST_WINDOW_VISIBLE_OR_FOCUSED",
        );
        report.windows.push(windows);
        launch.windows.push(windows);
      };
      launch.status = "ready";
      await hidden();
      if (selected.settingsIdleDelay) {
        const file = path.join(stateRoot, "go-core/chat/chat-lifecycle.json");
        const before = await document(file, 1024 * 1024);
        launch.settingsIdleDelay = { status: "started", before };
        await save();
        const delay = await bounded(
          application.evaluate(() => {
            const started = Date.now();
            Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 16000);
            return { started, finished: Date.now() };
          }),
          25000,
          "SETTINGS_IDLE_DELAY_UNKNOWN",
        );
        assert.ok(
          delay.finished - delay.started >= 16000,
          "SETTINGS_IDLE_DELAY_TOO_SHORT",
        );
        const after = await document(file, 1024 * 1024);
        assert.deepEqual(after, before, "GO_JOURNAL_CHANGED_DURING_IDLE_DELAY");
        launch.settingsIdleDelay = {
          status: "delay-observed",
          before,
          after,
          ...delay,
        };
        await ready(window, active, (observation) => {
          launch.settingsIdleDelay.lastReadiness = observation;
        });
        assert.deepEqual(
          launch.browserFailures,
          [],
          "BROWSER_POLL_FENCED_DURING_IDLE_DELAY",
        );
        await hidden();
        launch.settingsIdleDelay.status = "observed";
      }
      await save();
      return { window, settings, hidden };
    };
    const first = await start(1);
    let window = first.window;
    const { settings, hidden } = first;
    await hidden();
    if (selected.reopen) await captureJournal("fresh-ready");
    await capture("fresh-ready", settings.computer.computerId);
    // Ordinary preload/configuration IPC, one bounded mutation of disposable
    // settings. A Computer-generation change exercises withdrawal/publication
    // without granting a folder or manufacturing a Go admission.
    const renamed = await bounded(
      window.evaluate(() =>
        window.farol.configure({
          kind: "computer.rename",
          name: "Startup regression computer",
        }),
      ),
      5000,
      "SETTINGS_MUTATION_OUTCOME_UNKNOWN",
    );
    assert.equal(renamed.ok, true, "ZERO_AUTHORITY_SETTINGS_CHANGE_FAILED");
    assert.equal(
      renamed.snapshot.settings.computer.name,
      "Startup regression computer",
    );
    assert.equal(
      renamed.snapshot.settings.computer.generation,
      settings.computer.generation + 1,
    );
    assert.deepEqual(renamed.snapshot.settings.computer.workspaces, []);
    await window
      .getByRole("button", { name: "Settings", exact: true })
      .click({ timeout: 5000 });
    await window
      .getByRole("navigation", { name: "Settings navigation" })
      .getByRole("button", { name: "Appearance", exact: true })
      .click({ timeout: 5000 });
    await window
      .getByRole("region", { name: "Interface appearance", exact: true })
      .waitFor({ timeout: 5000 });
    await window
      .getByRole("button", { name: "Graphite", exact: true })
      .click({ timeout: 5000 });
    await window.waitForFunction(
      () => document.querySelector(".desktop")?.dataset.theme === "graphite",
      undefined,
      { timeout: 5000 },
    );
    unconfigured(await ready(window, active));
    let savedSettings = await document(
      path.join(stateRoot, "config.json"),
      256 * 1024,
    );
    assert.deepEqual(savedSettings.value.computer.workspaces, []);
    assert.equal(
      savedSettings.value.computer.name,
      "Startup regression computer",
    );
    assert.equal(
      savedSettings.value.computer.generation,
      settings.computer.generation + 1,
    );
    report.settingsSHA = savedSettings.sha256;
    launch.settings = savedSettings;
    await capture("settings-ui-zero-authority", settings.computer.computerId);
    if (selected.windowCloseReopen) {
      const projection = () =>
        bounded(
          application.evaluate(({ BrowserWindow }) => ({
            pid: process.pid,
            windows: BrowserWindow.getAllWindows().map((value) => ({
              id: value.id,
              contentsId: value.webContents.id,
              visible: value.isVisible(),
              focused: value.isFocused(),
            })),
          })),
          3000,
          "WINDOW_LIFETIME_PROJECTION_UNKNOWN",
        );
      const before = await projection();
      assert.equal(before.windows.length, 1, "WINDOW_LIFETIME_SHELL_COUNT");
      const journal = await captureJournal("before-window-close");
      const lifetime = (launch.windowLifetime = {
        status: "close-requested",
        before,
        journal,
      });
      await hidden();
      await save();
      const closed = window.waitForEvent("close", { timeout: 5000 });
      closed.catch(() => undefined);
      await window.close();
      await closed;
      let empty;
      const deadline = performance.now() + 5000;
      do {
        active();
        empty = await projection();
        if (empty.windows.length === 0) break;
        await new Promise((resolve) => setTimeout(resolve, 25));
      } while (performance.now() < deadline);
      assert.equal(empty.windows.length, 0, "WINDOW_CLOSE_NOT_OBSERVED");
      assert.equal(empty.pid, before.pid, "DESKTOP_CHANGED_ON_WINDOW_CLOSE");
      lifetime.closed = empty;
      lifetime.status = "reopen-requested";
      await save();
      const reopened = application.waitForEvent("window", { timeout: 15000 });
      reopened.catch(() => undefined);
      // Exercise the registered production callback without native focus or a
      // second process. An unknown close or reopen never reaches another attempt.
      await application.evaluate(({ app }) => {
        app.emit("activate");
      });
      window = await reopened;
      const bootstrap = await ready(window, active);
      assert.deepEqual(
        bootstrap.chatHistoryContext,
        launch.historyContext,
        "WINDOW_REOPEN_GO_CONTEXT_CHANGED",
      );
      assert.deepEqual(
        bootstrap.configuration.settings,
        savedSettings.value,
        "WINDOW_REOPEN_SETTINGS_CHANGED",
      );
      await hidden();
      const after = await projection();
      assert.equal(after.pid, before.pid, "DESKTOP_CHANGED_ON_WINDOW_REOPEN");
      assert.equal(after.windows.length, 1, "WINDOW_REOPEN_SHELL_COUNT");
      assert.notEqual(
        after.windows[0].id,
        before.windows[0].id,
        "WINDOW_REOPEN_REUSED_DESTROYED_SHELL",
      );
      assert.notEqual(
        after.windows[0].contentsId,
        before.windows[0].contentsId,
        "WINDOW_REOPEN_REUSED_DESTROYED_CONTENTS",
      );
      assert.deepEqual(
        await captureJournal("after-window-reopen"),
        journal,
        "GO_JOURNAL_CHANGED_ON_WINDOW_REOPEN",
      );
      assert.deepEqual(
        await document(path.join(stateRoot, "config.json"), 256 * 1024),
        savedSettings,
        "WINDOW_REOPEN_PERSISTED_SETTINGS_CHANGED",
      );
      await capture(
        "window-reopen-zero-authority",
        settings.computer.computerId,
      );
      zeroSends(site.driver.snapshot());
      lifetime.after = after;
      lifetime.status = "passed-hidden-close-reopen-same-go-generation";
      await save();
    }

    workspaceJourney: if (hasWorkspace) {
      // Only normal preload commands. No expected witness data is injected into
      // the production adapter.
      const configure = async (command) => {
        active();
        await hidden();
        const reply = await bounded(
          window.evaluate(
            (command) => window.farol.configure(command),
            command,
          ),
          20000,
          "READ_CONFIGURATION_OUTCOME_UNKNOWN",
        );
        zeroSends(site.driver.snapshot());
        await hidden();
        report.readDiscard.commands ??= [];
        report.readDiscard.commands.push({ command, reply });
        await save();
        return reply;
      };
      const added = await configure({ kind: "computer.add-workspace" });
      assert.equal(added.ok, true, "READ_WORKSPACE_ADD_FAILED");
      assert.equal(added.snapshot.settings.computer.workspaces.length, 1);
      const workspaceId =
        added.snapshot.settings.computer.workspaces[0].workspaceId;
      const settingsReport = (report.readDiscard.settingsCommands = {
        observations: [],
        commands: [],
        syntheticNames: {
          included: readCanary.relativePath,
          excludedDirectory: settingsExcludedCanaries.directory,
          excludedDirectoryChild: settingsExcludedCanaries.child,
          excludedFile: settingsExcludedCanaries.file,
        },
        sourceBinding: {
          packageSourceCommit: inputs.identity.sourceCommit,
          productionMainSHA: inputs.mainSHA,
          settingsWitnessSourceSHA: report.settingsWitnessSourceSHA,
        },
        executorOrigin:
          "Not instrumented by Settings replies; exact packaged production source must tie commands to the Go owner executor",
      });
      const observeSettings = async (
        label,
        currentSettings,
        observations = settingsReport.observations,
        witness = settingsAuthorityWitness,
      ) => {
        const physical = {
          coreRoot: await physicalDirectory(path.join(stateRoot, "go-core")),
          computerRoot: await physicalDirectory(
            path.join(stateRoot, "go-core/computer"),
          ),
          chatRoot: await physicalDirectory(
            path.join(stateRoot, "go-core/chat"),
          ),
          workspaceRoot: await physicalDirectory(workspaceRoot),
        };
        assert.deepEqual(physical.coreRoot, launch.physical.coreRoot);
        assert.deepEqual(physical.chatRoot, launch.physical.chatRoot);
        assert.deepEqual(physical.workspaceRoot, workspacePhysical);
        const profile = await document(
          path.join(physical.coreRoot.path, "profile.json"),
          4096,
        );
        assert.deepEqual(
          profile,
          launch.goProfile,
          "SETTINGS_GO_PROFILE_CHANGED",
        );
        const access = await document(
          path.join(physical.computerRoot.path, "computer-access.json"),
          1024 * 1024,
        );
        const chat = await document(
          path.join(physical.chatRoot.path, "chat-lifecycle.json"),
          1024 * 1024,
        );
        const configuration = await document(
          path.join(stateRoot, "config.json"),
          256 * 1024,
        );
        const observed = {
          label,
          profile,
          access,
          chat,
          configuration,
          settings: currentSettings,
          physical,
        };
        const previous = observations.at(-1);
        observations.push(observed);
        await save();
        assert.deepEqual(
          configuration.value,
          currentSettings,
          "SETTINGS_SNAPSHOT_NOT_RETAINED",
        );
        // Separate read of the same known roots; captureJournal and its
        // ready/read/Discard/retirement protections remain unchanged.
        journalWitness(chat.value, profile.value.profileId, physical.chatRoot);
        observed.counters = witness(observed, previous);
        zeroSends(site.driver.snapshot());
        await save();
        return observed;
      };
      let settingsCurrent = added.snapshot.settings;

      for (const command of [
        folderGuide(settingsCurrent, selected.buildId, workspaceId),
        { kind: "computer.list-workspace", workspaceId, relativePath: "." },
      ]) {
        const before = await observeSettings(
          `before-${command.kind}`,
          settingsCurrent,
        );
        const reply = await configure(command);
        const commandReport = { command, reply, before: before.label };
        settingsReport.commands.push(commandReport);
        await save();
        if (reply.snapshot.status === "ready")
          settingsCurrent = reply.snapshot.settings;
        const after = await observeSettings(
          `after-${command.kind}`,
          settingsCurrent,
        );
        commandReport.after = after.label;
        assert.equal(reply.ok, true, "SETTINGS_COMMAND_FAILED");
        if (command.kind === "computer.guide-folder") {
          confirmedGuide(command, reply);
          const checked = settingsCurrent.computer.workspaces[0].accessCheck;
          assert.equal(checked?.buildId, selected.buildId);
          assert.equal(
            checked?.computerGeneration,
            settingsCurrent.computer.generation,
          );
          assert.deepEqual(
            checked?.rootIdentity,
            settingsCurrent.computer.workspaces[0].rootIdentity,
          );
        } else
          commandReport.list = settingsListWitness(
            reply.evidence,
            workspaceId,
            ".",
            readCanary.relativePath,
          );
        await save();
      }
      settingsReport.passed = true;
      await save();
      if (selected.editSnapshot) {
        const editReport = (report.editSnapshot = {
          limits: snapshotLimits,
          controlPath:
            "Existing normal window.farol.configure; React Settings has no Prepare/edit/Cancel controls. Real edit UI acceptance remains open.",
          executorOrigin:
            "Source-bound normal packaged main -> configuration/computer/folder.ts -> computer.folder.prepare and computer.folder.preview -> the Go folder owner; no independent Go RPC counter",
          sourceBinding: {
            packageSourceCommit: inputs.identity.sourceCommit,
            productionMainSHA: inputs.mainSHA,
            core: inputs.core,
            inputs: inputs.editSnapshotInputs,
            witnessSourceSHA: report.snapshotWitnessSourceSHA,
          },
          observations: [settingsReport.observations.at(-1)],
          commands: [],
        });
        const observeEdit = (label, access) =>
          observeSettings(
            label,
            settingsCurrent,
            editReport.observations,
            (observed, previous) =>
              snapshotAuthorityWitness(observed, previous, access),
          );
        const editCommand = async (command, access) => {
          const reply = await configure(command);
          editReport.commands.push({ command, reply });
          await save();
          assert.equal(reply.ok, true, "EDIT_SNAPSHOT_COMMAND_FAILED");
          assert.equal(reply.snapshot.status, "ready");
          settingsCurrent = reply.snapshot.settings;
          return {
            reply,
            observed: await observeEdit(`after-${command.kind}`, access),
          };
        };
        const writeGuide = folderGuide(
          settingsCurrent,
          selected.buildId,
          workspaceId,
          { access: "write" },
        );
        const verified = await editCommand(writeGuide, "write");
        confirmedGuide(writeGuide, verified.reply);
        assert.equal(
          settingsCurrent.setup.computer.verified?.buildId,
          selected.buildId,
        );
        assert.equal(
          settingsCurrent.setup.computer.verified?.protocol,
          "mutable-workspace/1",
        );
        const canaryPath = path.join(workspaceRoot, readCanary.relativePath);
        const originalBytes = await regular(canaryPath, 256 * 1024);
        assert.deepEqual(originalBytes, Buffer.from(readCanary.text, "utf8"));
        const prepared = await editCommand(
          { kind: "computer.prepare-workspace-edit", workspaceId },
          "write",
        );
        const preview = prepared.reply.evidence;
        editReport.rawFile = settingsSnapshotWitness(
          preview,
          verified.observed,
          prepared.observed,
          originalBytes,
          await regular(canaryPath, 256 * 1024),
          readCanary.relativePath,
        );
        assert.ok(
          Date.parse(preview.expiresAt) > Date.now(),
          "EDIT_SNAPSHOT_ALREADY_EXPIRED",
        );
        editReport.preview = preview;
        await save();
        const cancelCommand = {
          kind: "computer.cancel-workspace-edit",
          operationId: preview.operationId,
        };
        const cancelled = await editCommand(cancelCommand, "write");
        snapshotCancelWitness(
          cancelCommand,
          cancelled.reply,
          preview,
          verified.observed.settings,
        );
        snapshotUnchangedWitness(
          verified.observed,
          cancelled.observed,
          originalBytes,
          await regular(canaryPath, 256 * 1024),
        );
        const readGuide = folderGuide(
          settingsCurrent,
          selected.buildId,
          workspaceId,
          { access: "read" },
        );
        const restored = await editCommand(readGuide, "read");
        confirmedGuide(readGuide, restored.reply);
        settingsAuthorityWitness(restored.observed);
        assert.equal(
          settingsCurrent.setup.computer.verified?.workspaceId,
          workspaceId,
        );
        assert.equal(
          settingsCurrent.setup.computer.verified?.configRevision,
          settingsCurrent.computer.generation,
        );
        assert.equal(
          settingsCurrent.setup.computer.verified?.buildId,
          selected.buildId,
        );
        assert.equal(
          settingsCurrent.setup.computer.verified?.protocol,
          "readonly-workspace/1",
        );
        assert.deepEqual(await regular(canaryPath, 256 * 1024), originalBytes);
        editReport.readAccessRestoredAndVerified = true;
        editReport.passed = true;
        await save();
      }
      // Normal Home/Settings startup keeps Browser lazy. Open its exact fixture
      // page before the observation-only Check connection command.
      const opened = await configure({ kind: "chatgpt.open-browser" });
      assert.equal(opened.ok, true, "READ_FIXTURE_BROWSER_OPEN_FAILED");
      const readiness = await configure({ kind: "chatgpt.verify" });
      assert.equal(readiness.ok, true, "READ_FIXTURE_READINESS_FAILED");
      assert.equal(readiness.evidence?.kind, "chatgpt.readiness");
      assert.equal(readiness.evidence.state, "authenticated");
      const configured = readiness.snapshot.settings;
      const workspace = approvedSettingsWitness(
        configured,
        workspaceRoot,
        workspacePhysical,
        selected.buildId,
      );
      report.readDiscard.settings = configured;

      const prepared = await configure({
        kind: "chatgpt.prepare-readonly-task",
        workspaceId,
      });
      assert.equal(prepared.ok, true, "READ_PREVIEW_FAILED");
      retainedApprovedSettings(prepared.snapshot.settings, configured);
      previewWitness(prepared.evidence, workspace);
      launch.readPreview = prepared.evidence;

      const previewJournal = await captureJournal("read-preview");
      await capture("read-preview-approved", settings.computer.computerId);
      const legacyPath = path.join(
        stateRoot,
        "chatgpt-task-journal/chatgpt-task-journal.json",
      );
      const legacyPrepared = await document(legacyPath, 65536);
      legacyPreviewWitness(
        legacyPrepared.value,
        launch.readPreview.operationId,
        "prepared",
      );
      report.readDiscard.legacyPrepared = legacyPrepared;

      const repeated = await configure({
        kind: "chatgpt.prepare-readonly-task",
        workspaceId,
      });
      assert.equal(repeated.ok, true, "READ_DUPLICATE_PREPARE_FAILED");
      assert.deepEqual(
        repeated.evidence,
        launch.readPreview,
        "READ_DUPLICATE_PREVIEW_CHANGED",
      );
      retainedApprovedSettings(repeated.snapshot.settings, configured);
      assert.deepEqual(
        await captureJournal("duplicate-read-preview"),
        previewJournal,
        "READ_DUPLICATE_ADMISSION_WRITES",
      );
      assert.deepEqual(
        await document(legacyPath, 65536),
        legacyPrepared,
        "READ_DUPLICATE_LEGACY_PREPARE_WRITES",
      );
      await capture(
        "duplicate-read-preview-approved",
        settings.computer.computerId,
      );

      const operationId = launch.readPreview.operationId;

      const discarded = await configure({
        kind: "chatgpt.cancel-readonly-task",
        operationId,
      });
      assert.equal(discarded.ok, true, "READ_DISCARD_NOT_CONFIRMED");
      retainedApprovedSettings(discarded.snapshot.settings, configured);

      launch.readDiscarded = true;
      const discardedJournal = await captureJournal(
        "explicit-discard-cancel-ack",
      );
      await capture("explicit-discard-approved", settings.computer.computerId);
      const legacyDiscarded = await document(legacyPath, 65536);
      legacyPreviewWitness(
        legacyDiscarded.value,
        operationId,
        "delivery_acknowledged",
      );
      assert.equal(
        legacyDiscarded.value.createdAt,
        legacyPrepared.value.createdAt,
      );
      report.readDiscard.legacyDiscarded = legacyDiscarded;
      // A known successful discard permits this explicit idempotence probe.
      // Refused/unknown first discard throws above and can never reach it.
      const duplicateDiscard = await configure({
        kind: "chatgpt.cancel-readonly-task",
        operationId,
      });
      assert.equal(duplicateDiscard.ok, false);
      assert.equal(duplicateDiscard.error, "CHATGPT_TASK_PREVIEW_NOT_FOUND");
      retainedApprovedSettings(duplicateDiscard.snapshot.settings, configured);
      assert.deepEqual(
        await captureJournal("duplicate-discard-no-writes"),
        discardedJournal,
        "READ_DUPLICATE_DISCARD_WRITES",
      );
      assert.deepEqual(
        await document(legacyPath, 65536),
        legacyDiscarded,
        "READ_DUPLICATE_LEGACY_DISCARD_WRITES",
      );
      await capture("duplicate-discard-approved", settings.computer.computerId);
      savedSettings = await document(
        path.join(stateRoot, "config.json"),
        256 * 1024,
      );
      retainedApprovedSettings(savedSettings.value, configured);
      report.settingsSHA = savedSettings.sha256;
      launch.settings = savedSettings;
    }
    await hidden();
    active();
    await close();
    await capture(
      selected.readDiscard
        ? "confirmed-quit-read-discard"
        : "confirmed-quit-zero-authority",
      settings.computer.computerId,
    );
    if (selected.reopen) {
      // Only this straight-line success path can launch the one successor.
      // No relaunch is reachable from catch/finally or an unknown receipt.
      permitReopen(report.launches[0], freshReopen);
      active();
      const reattested = await attest(selected);
      assert.deepEqual(reattested, inputs, "ARTIFACT_CHANGED_BEFORE_REOPEN");
      await assert.rejects(fs.lstat(path.join(stateRoot, "running.json")), {
        code: "ENOENT",
      });
      const beforeReopen = await document(
        path.join(stateRoot, "config.json"),
        256 * 1024,
      );
      assert.deepEqual(
        beforeReopen,
        savedSettings,
        "SETTINGS_CHANGED_BEFORE_REOPEN",
      );
      const first = report.launches[0];
      assert.deepEqual(
        await physicalDirectory(first.physical.coreRoot.path),
        first.physical.coreRoot,
        "REOPEN_PHYSICAL_ROOT_CHANGED",
      );
      assert.deepEqual(
        await physicalDirectory(first.physical.chatRoot.path),
        first.physical.chatRoot,
        "REOPEN_PHYSICAL_ROOT_CHANGED",
      );
      assert.deepEqual(
        await document(
          path.join(first.physical.coreRoot.path, "profile.json"),
          4096,
        ),
        first.goProfile,
        "REOPEN_GO_PROFILE_CHANGED",
      );
      assert.deepEqual(
        await document(
          path.join(first.physical.chatRoot.path, "chat-lifecycle.json"),
          1024 * 1024,
        ),
        first.retiredJournal,
        "REOPEN_RETIRED_JOURNAL_CHANGED",
      );
      const reopened = await start(2);
      // Capture the new owner before optional UI assertions. Failure of an
      // unrelated navigation check must not erase its cleanup correlation.
      await captureJournal(
        "reopen-ready",
        report.launches[0].readyJournal.value,
      );
      if (!freshReopen)
        await captureHandoff(report.launches[0].terminalHandoff);

      if (selected.readDiscard) {
        retainedApprovedSettings(reopened.settings, savedSettings.value);
        approvedSettingsWitness(
          reopened.settings,
          workspaceRoot,
          workspacePhysical,
          selected.buildId,
        );
        assert.deepEqual(
          await physicalDirectory(workspaceRoot),
          workspacePhysical,
          "READ_REOPEN_WORKSPACE_PHYSICAL_CHANGED",
        );
        assert.equal(
          (
            await regular(path.join(workspaceRoot, readCanary.relativePath))
          ).toString("utf8"),
          readCanary.text,
        );
        assert.deepEqual(
          await document(
            path.join(
              stateRoot,
              "chatgpt-task-journal/chatgpt-task-journal.json",
            ),
            65536,
          ),
          report.readDiscard.legacyDiscarded,
          "READ_REOPEN_LEGACY_JOURNAL_CHANGED",
        );
        // This journey opened Browser in a configured profile. Use ordinary
        // navigation instead of assuming its retained surface is fresh Home.
        await reopened.window
          .getByRole("button", { name: "Home", exact: true })
          .click({ timeout: 5000 });
      } else {
        retainedSettings(reopened.settings, savedSettings.value);
        // Incomplete Setup starts on Welcome even when openAtLaunch is Home.
        // Navigate explicitly before asserting the retained Home state.
        await reopened.window
          .getByRole("button", { name: "Home", exact: true })
          .click({ timeout: 5000 });
      }
      await reopened.window
        .locator("[data-home-view]")
        .waitFor({ state: "visible", timeout: 5000 });
      await reopened.window
        .getByRole("button", { name: "Home", exact: true })
        .waitFor({ state: "visible", timeout: 5000 });
      await reopened.window.waitForFunction(
        () => document.querySelector(".desktop")?.dataset.theme === "graphite",
        undefined,
        { timeout: 5000 },
      );
      launch.appearance = await bounded(
        reopened.window.evaluate(() => {
          const saved = JSON.parse(
            localStorage.getItem("farol.appearance.v1") ?? "null",
          );
          return {
            persistedTheme: saved?.theme,
            renderedTheme: document.querySelector(".desktop")?.dataset.theme,
          };
        }),
        3000,
        "REOPEN_APPEARANCE_UNKNOWN",
      );
      assert.deepEqual(launch.appearance, {
        persistedTheme: "graphite",
        renderedTheme: "graphite",
      });

      const reopenedSettings = await document(
        path.join(stateRoot, "config.json"),
        256 * 1024,
      );
      if (selected.readDiscard)
        retainedApprovedSettings(reopenedSettings, savedSettings);
      else retainedSettings(reopenedSettings.value, savedSettings.value);
      launch.settings = reopenedSettings;
      await capture(
        selected.readDiscard
          ? "reopen-ready-retained-approval"
          : "reopen-ready-zero-authority",
        settings.computer.computerId,
      );
      await reopened.hidden();
      active();
      await close();
      await capture(
        selected.readDiscard
          ? "reopen-confirmed-quit-retained-approval"
          : "reopen-confirmed-quit-zero-authority",
        settings.computer.computerId,
      );
    }
    report.scenarioPassed = true;
  } catch (error) {
    if (launch) {
      launch.journeyError = String(error);
      if (launch.status !== "confirmed-clean-quit")
        launch.status = "failed-or-unknown";
    }
    throw error;
  } finally {
    // A failed/unknown launch is never relaunched. A requested but unknown quit
    // is never retried or reinterpreted as clean; preserve the profile for Lead.
    if (
      application &&
      launch.cleanup.launchResolved &&
      !launch.cleanup.closeRequested
    ) {
      try {
        await close();
      } catch (error) {
        launch.cleanup.closeError = String(error);
      }
    }
    if (site) {
      report.ledger = site.driver.snapshot();
      try {
        zeroSends(report.ledger);
      } catch (error) {
        report.cleanup.ledgerError = String(error);
      }
      try {
        await bounded(site.close(), 3000, "FIXTURE_CLOSE_UNKNOWN");
        report.cleanup.siteClosed = true;
      } catch (error) {
        report.cleanup.siteError = String(error);
      }
    }
    process.off("SIGINT", cancel);
    process.off("SIGTERM", cancel);
    try {
      assertProfileDisposalEligible(report, selected.reopen ? 2 : 1);
      await fs.rm(temporary, { recursive: true });
      report.cleanup.temporaryRemoved = true;
    } catch (error) {
      report.cleanup.retainedReason = String(error);
    }
    await save();
  }
  cleanClosure(report.cleanup);
  assert.equal(report.cleanup.temporaryRemoved, true, "RESOURCES_RETAINED");
  assert.equal(report.scenarioPassed, true);
}

function selfTest() {
  let checks = 0;
  const pass = (call) => {
    call();
    checks++;
  };
  const reject = (call) => {
    assert.throws(call);
    checks++;
  };
  const nativeInfo = (microseconds) => {
    const value = Buffer.alloc(136);
    value.writeUInt32LE(101, 12);
    value.writeUInt32LE(100, 16);
    value.writeBigUInt64LE(42n, 120);
    value.writeBigUInt64LE(microseconds, 128);
    return value.toString("base64");
  };
  const nativeFixture = {
    before: nativeInfo(1n),
    after: nativeInfo(1n),
    executable: "/app/Electron",
  };
  pass(() =>
    assert.deepEqual(parseNativeExecutableWitness(nativeFixture, 101), {
      executable: "/app/Electron",
      parentPid: 100,
      startSeconds: "42",
      startMicroseconds: "1",
    }),
  );
  reject(() =>
    parseNativeExecutableWitness(
      { ...nativeFixture, after: nativeInfo(2n) },
      101,
    ),
  );
  reject(() => parseNativeExecutableWitness(nativeFixture, 102));
  reject(() =>
    parseNativeExecutableWitness({ ...nativeFixture, before: "" }, 101),
  );
  const launcherFixture = {
    packaged: true,
    guardianPid: 100,
    marker: { pid: 101, processStart: "start" },
    desktop: { pid: 101, ppid: 100, executable: "/app/Electron" },
    children: [
      {
        pid: 101,
        parentPid: 100,
        processStart: "start",
        command: "/app/Electron /app/main",
      },
    ],
    expectedExecutable: "/app/Electron",
    nativeExecutable: {
      executable: "/app/Electron",
      parentPid: 100,
      startSeconds: "42",
      startMicroseconds: "1",
    },
    nativeExecutableBefore: {
      executable: "/app/Electron",
      parentPid: 100,
      startSeconds: "42",
      startMicroseconds: "1",
    },
  };
  pass(() => qualifyDesktopMain(launcherFixture));
  pass(() =>
    qualifyDesktopMain({
      ...launcherFixture,
      packaged: false,
      guardianPid: 101,
    }),
  );
  for (const changed of [
    { marker: { ...launcherFixture.marker, pid: 102 } },
    { marker: { ...launcherFixture.marker, processStart: "changed" } },
    { desktop: { ...launcherFixture.desktop, ppid: 99 } },
    { desktop: { ...launcherFixture.desktop, executable: "/other/Electron" } },
    { children: [] },
    { children: [launcherFixture.children[0], launcherFixture.children[0]] },
    { children: [{ ...launcherFixture.children[0], parentPid: 99 }] },
    { nativeExecutable: { executable: "/other/Electron", parentPid: 100 } },
    { nativeExecutable: { executable: "/app/Electron", parentPid: 99 } },
    {
      nativeExecutable: {
        executable: "/app/Electron",
        parentPid: 100,
        startSeconds: "42",
        startMicroseconds: "2",
      },
    },
    { nativeExecutable: null },
  ])
    reject(() => qualifyDesktopMain({ ...launcherFixture, ...changed }));
  const profile = {
    schema: "farol-native-profile/2",
    profileId: "12345678-1234-1234-1234-123456789abc",
    computerId: "computer-test",
  };
  const access = {
    schema: 1,
    profileId: profile.profileId,
    ownerId: "owner-desktop",
    computerId: profile.computerId,
    revision: "0",
    generation: "0",
    seenApproval: false,
    approval: null,
    participants: {},
  };
  pass(() => zeroAuthority(profile, access, profile.computerId));
  const emptyConsent = {
    ...access,
    revision: "1",
    generation: "1",
    seenApproval: true,
    approval: {
      ownerId: access.ownerId,
      computerId: profile.computerId,
      generation: "1",
      workspaces: [],
      excludedPaths: [],
      capabilities: null,
      network: "none",
      commands: "none",
      expiresAt: 1791800000000,
    },
  };
  pass(() => zeroAuthority(profile, emptyConsent, profile.computerId));
  pass(() =>
    zeroAuthority(
      profile,
      {
        ...emptyConsent,
        approval: {
          ...emptyConsent.approval,
          capabilities: [],
          filePolicy: "approved-roots-v1",
        },
      },
      profile.computerId,
    ),
  );
  for (const change of [
    (v) => {
      v.approval.workspaces = [{ root: "/synthetic" }];
    },
    (v) => {
      v.approval.excludedPaths = [{ path: "/synthetic" }];
    },
    (v) => {
      v.approval.capabilities = ["workspace.read"];
    },
    (v) => {
      v.approval.capabilities = { length: 0 };
    },
    (v) => {
      v.approval.commands = "workspace";
    },
    (v) => {
      v.approval.network = "approved";
    },
    (v) => {
      v.approval.ownerId = "other";
    },
    (v) => {
      v.approval.computerId = "other";
    },
    (v) => {
      v.approval.generation = "2";
    },
    (v) => {
      v.approval.filePolicy = "unknown";
    },
    (v) => {
      v.approval.extra = true;
    },
    (v) => {
      v.approval.expiresAt = Infinity;
    },
    (v) => {
      v.participants = { unexpected: {} };
    },
    (v) => {
      v.seenApproval = false;
    },
    (v) => {
      v.revision = "0";
    },
    (v) => {
      v.generation = "18446744073709551616";
    },
  ]) {
    const changed = structuredClone(emptyConsent);
    change(changed);
    reject(() => zeroAuthority(profile, changed, profile.computerId));
  }
  pass(() =>
    zeroAuthority(
      { ...profile, schema: "farol-native-profile/1" },
      access,
      profile.computerId,
    ),
  );
  reject(() =>
    zeroAuthority(
      { ...profile, schema: "farol-native-profile/3" },
      access,
      profile.computerId,
    ),
  );
  for (const [key, value] of [
    ["approval", { workspaces: [] }],
    ["participants", { fabricated: {} }],
    ["revision", "1"],
    ["generation", "1"],
    ["seenApproval", true],
    ["profileId", "wrong-profile"],
    ["computerId", "wrong-computer"],
    ["ownerId", "wrong-owner"],
    ["schema", 2],
  ])
    reject(() =>
      zeroAuthority(profile, { ...access, [key]: value }, profile.computerId),
    );
  const ledger = { attemptedSends: 0, acceptedSends: 0, ledger: [], turns: [] };
  pass(() => zeroSends(ledger));
  for (const mutation of [
    { attemptedSends: 1 },
    { acceptedSends: 1 },
    { ledger: [{}] },
    { turns: [{}] },
  ])
    reject(() => zeroSends({ ...ledger, ...mutation }));
  const cleanup = {
    launchResolved: true,
    closeRequested: true,
    exitObserved: true,
    exitCode: 0,
    signal: null,
    drained: true,
    runMarkerRemoved: true,
    siteClosed: true,
  };
  pass(() => cleanClosure(cleanup));
  for (const [key, value] of Object.entries(cleanup))
    reject(() =>
      cleanClosure({
        ...cleanup,
        [key]:
          typeof value === "boolean" ? false : key === "signal" ? "SIGKILL" : 1,
      }),
    );
  const failedIdentity = { journeyError: "DESKTOP_IDENTITY_UNKNOWN" };
  pass(() =>
    assert.equal(statusAfterObservedQuit(failedIdentity), "failed-or-unknown"),
  );
  pass(() => assert.equal(statusAfterObservedQuit({}), "confirmed-clean-quit"));
  const disposal = {
    launches: [
      {
        status: "confirmed-clean-quit",
        cleanup,
        desktopIdentity: { guardianPid: 100, desktopPid: 101 },
      },
    ],
    cleanup,
    scenarioPassed: true,
  };
  pass(() => assertProfileDisposalEligible(disposal, 1));
  reject(() =>
    assertProfileDisposalEligible({ ...disposal, scenarioPassed: false }, 1),
  );
  reject(() =>
    assertProfileDisposalEligible(
      {
        ...disposal,
        launches: [
          {
            ...disposal.launches[0],
            journeyError: failedIdentity.journeyError,
          },
        ],
      },
      1,
    ),
  );
  reject(() =>
    assertProfileDisposalEligible(
      {
        ...disposal,
        launches: [
          {
            ...disposal.launches[0],
            journeyError: failedIdentity.journeyError,
            status: statusAfterObservedQuit(failedIdentity),
          },
        ],
      },
      1,
    ),
  );
  reject(() =>
    assertProfileDisposalEligible(
      {
        ...disposal,
        launches: [{ ...disposal.launches[0], desktopIdentity: undefined }],
      },
      1,
    ),
  );
  const args = [
    "--candidate-root",
    "/tmp/candidate",
    "--source-sha",
    "a".repeat(40),
    "--build-id",
    "b".repeat(64),
  ];
  pass(() => assert.equal(selection(args).mode, "--check"));
  pass(() =>
    assert.equal(
      selection(["--window-close-reopen", ...args]).windowCloseReopen,
      true,
    ),
  );
  reject(() =>
    selection(["--window-close-reopen", "--window-close-reopen", ...args]),
  );

  reject(() => selection(["--window-close-reopen", "--reopen", ...args]));
  pass(() =>
    assert.equal(selection(["--run-native", ...args]).mode, "--run-native"),
  );
  for (const extra of [
    ["--build-only"],
    ["--run-native", "--check"],
    ["--source-sha", "a".repeat(40)],
    ["--artifact-sha", "c".repeat(64)],
    ["--packaged", `/tmp/${productBundleName}`],
  ])
    reject(() => selection([...args, ...extra]));
  reject(() => selection([]));
  reject(() =>
    selection(
      args.map((value) => (value === "/tmp/candidate" ? "relative" : value)),
    ),
  );
  const selected = selection(args);
  const packageArgs = [
    "--packaged",
    `/tmp/${productBundleName}`,
    "--artifact-metadata",
    "/tmp/artifact.json",
    "--artifact-sha",
    "c".repeat(64),
    "--source-sha",
    "a".repeat(40),
    "--build-id",
    "b".repeat(64),
  ];
  pass(() => assert.equal(selection(packageArgs).mode, "--check"));
  pass(() => assert.equal(selection(packageArgs).reopen, false));
  pass(() =>
    assert.equal(selection(["--reopen", ...packageArgs]).reopen, true),
  );
  pass(() =>
    assert.equal(
      selection(["--run-native", "--reopen", ...packageArgs]).mode,
      "--run-native",
    ),
  );
  reject(() => selection(["--reopen", ...args]));
  reject(() => selection(["--reopen", "--reopen", ...packageArgs]));
  pass(() =>
    assert.equal(
      selection(["--settings-idle-delay", "--reopen", ...packageArgs])
        .settingsIdleDelay,
      true,
    ),
  );
  for (const extra of [[], ["--read-discard"], ["--settings-idle-delay"]]) {
    reject(() =>
      selection([
        "--settings-idle-delay",
        ...extra,
        ...(extra.length ? ["--reopen"] : []),
        ...packageArgs,
      ]),
    );
  }
  reject(() => selection(["--settings-idle-delay", ...args]));
  reject(() => selection(packageArgs.slice(0, 4)));
  reject(() =>
    selection(packageArgs.filter((value, index) => index !== 4 && index !== 5)),
  );
  const identity = {
    sourceDirty: false,
    sourceCommit: selected.sourceSHA,
    buildId: selected.buildId,
  };
  pass(() => pins(identity, selected));
  reject(() => pins({ ...identity, sourceDirty: true }, selected));
  reject(() => pins({ ...identity, sourceCommit: "d".repeat(40) }, selected));
  reject(() => pins({ ...identity, buildId: "d".repeat(64) }, selected));
  const settings = {
    computer: {
      computerId: "computer-test",
      name: "Startup regression computer",
      generation: 2,
      workspaces: [],
    },
    setup: { computer: { verified: null }, chatgpt: { verified: null } },
  };
  pass(() => retainedSettings(structuredClone(settings), settings));
  for (const mutation of [
    { computerId: "replacement" },
    { name: "reset" },
    { generation: 1 },
    { workspaces: [{}] },
  ])
    reject(() =>
      retainedSettings(
        { ...settings, computer: { ...settings.computer, ...mutation } },
        settings,
      ),
    );
  for (const key of ["computer", "chatgpt"])
    reject(() =>
      retainedSettings(
        {
          ...settings,
          setup: { ...settings.setup, [key]: { verified: true } },
        },
        settings,
      ),
    );
  const physical = { Device: "1", Inode: "2", OwnerUID: "501" };
  const journal = {
    version: 3,
    root: { Device: 1, Inode: 2, OwnerUID: 501 },
    scope: { ProfileID: profile.profileId, BackendGeneration: "first" },
    incarnations: ["first"],
    writes: [],
    retirement: null,
  };
  const successor = {
    ...journal,
    scope: { ...journal.scope, BackendGeneration: "second" },
    incarnations: ["first", "second"],
  };
  const retired = (value) => ({
    ...value,
    retirement: {
      Scope: value.scope,
      Root: value.root,
      PreviousRevision: 0,
      Revision: 1,
      Turns: [],
    },
  });
  pass(() => journalWitness(journal, profile.profileId, physical));
  pass(() =>
    journalWitness(
      retired(journal),
      profile.profileId,
      physical,
      undefined,
      true,
    ),
  );
  pass(() => journalWitness(successor, profile.profileId, physical, journal));
  pass(() =>
    journalWitness(
      retired(successor),
      profile.profileId,
      physical,
      journal,
      true,
    ),
  );
  for (const mutation of [
    { version: 1 },
    { version: 2 },
    { version: 4 },
    { scope: { ...journal.scope, ProfileID: "other" } },
    { scope: { ...journal.scope, BackendGeneration: "" } },
    { root: { ...journal.root, Inode: 3 } },
    { root: { ...journal.root, Device: Number.MAX_SAFE_INTEGER + 1 } },
    { writes: [{}] },
    { incarnations: [] },
    { retirement: retired(journal).retirement },
  ])
    reject(() =>
      journalWitness({ ...journal, ...mutation }, profile.profileId, physical),
    );
  reject(() =>
    journalWitness(
      { ...successor, scope: journal.scope, incarnations: ["first", "first"] },
      profile.profileId,
      physical,
      journal,
    ),
  );
  reject(() =>
    journalWitness(
      { ...successor, incarnations: ["second"] },
      profile.profileId,
      physical,
      journal,
    ),
  );
  reject(() =>
    journalWitness(successor, profile.profileId, physical, journal, true),
  );
  for (const mutation of [
    { Scope: successor.scope },
    { Root: { ...journal.root, Inode: 3 } },
    { PreviousRevision: 1 },
    { Revision: 2 },
    { Turns: [{}] },
  ])
    reject(() =>
      journalWitness(
        {
          ...retired(journal),
          retirement: { ...retired(journal).retirement, ...mutation },
        },
        profile.profileId,
        physical,
        undefined,
        true,
      ),
    );
  const quit = {
    schema: 1,
    at: "2026-10-04T12:00:01.000Z",
    drained: true,
    unconfirmed: [],
  };
  const marker = { startedAt: "2026-10-04T12:00:00.000Z" };
  pass(() => quitWitness(quit, marker));
  pass(() =>
    quitWitness(
      { ...quit, at: "2026-10-04T12:00:03.000Z" },
      { startedAt: "2026-10-04T12:00:02.000Z" },
      quit,
    ),
  );
  for (const mutation of [
    { schema: 2 },
    { drained: false },
    { unconfirmed: ["go-core"] },
    { at: "invalid" },
    { at: "2026-10-04T11:59:59.000Z" },
  ])
    reject(() => quitWitness({ ...quit, ...mutation }, marker));
  reject(() => quitWitness(quit, marker, quit));
  const publication = {
    Binding: {
      ...journal.scope,
      BuildID: "b".repeat(64),
      ParentRoot: journal.root,
      ChatRoot: journal.root,
      HostLifetimeID: "first-host",
      ChildLaunchID: "first-child",
    },
  };
  const handoff = {
    Version: 1,
    Origin: "LIVE_OWNER_CALLBACK",
    Stage: "CHILD_TERMINATED",
    Publication: publication,
    ACK: { Publication: publication },
    Terminal: {
      Publication: publication,
      Kind: "NORMAL_EXIT",
      StopMode: "GRACEFUL_STOP",
      ExitCode: 0,
      Signal: "",
    },
    Consumption: null,
  };
  const consumed = {
    ...handoff,
    Stage: "SUCCESSOR_CONSUMED",
    Consumption: {
      PreviousHostDrainConfirmed: true,
      Next: successor.scope,
      NextBinding: {
        ...publication.Binding,
        BackendGeneration: "second",
        HostLifetimeID: "second-host",
        ChildLaunchID: "second-child",
      },
    },
  };
  pass(() =>
    handoffWitness(handoff, journal.scope, publication.Binding.BuildID),
  );
  pass(() =>
    handoffWitness(
      consumed,
      successor.scope,
      publication.Binding.BuildID,
      handoff,
    ),
  );
  for (const mutation of [
    { Version: 2 },
    { Origin: "JOURNAL_REPLAY" },
    { Stage: "HOST_ACKNOWLEDGED" },
    { Stage: "child_terminated" },
    { ACK: null },
    { Consumption: {} },
    { Terminal: { ...handoff.Terminal, StopMode: "FORCED_STOP" } },
    { Terminal: { ...handoff.Terminal, ExitCode: 1 } },
    { Terminal: { ...handoff.Terminal, Signal: "SIGKILL" } },
  ])
    reject(() =>
      handoffWitness(
        { ...handoff, ...mutation },
        journal.scope,
        publication.Binding.BuildID,
      ),
    );
  reject(() => handoffWitness(handoff, journal.scope, "wrong-build"));
  for (const mutation of [
    { PreviousHostDrainConfirmed: false },
    { Next: journal.scope },
    {
      NextBinding: {
        ...consumed.Consumption.NextBinding,
        HostLifetimeID: "first-host",
      },
    },
    {
      NextBinding: {
        ...consumed.Consumption.NextBinding,
        ChildLaunchID: "first-child",
      },
    },
    {
      NextBinding: {
        ...consumed.Consumption.NextBinding,
        BuildID: "wrong-build",
      },
    },
  ])
    reject(() =>
      handoffWitness(
        { ...consumed, Consumption: { ...consumed.Consumption, ...mutation } },
        successor.scope,
        publication.Binding.BuildID,
        handoff,
      ),
    );
  const launch = {
    status: "confirmed-clean-quit",
    cleanup,
    quitReceipt: { value: quit },
    retiredJournal: { value: retired(journal) },
    terminalHandoff: { value: { Stage: "CHILD_TERMINATED" } },
    terminalLedger: ledger,
  };
  pass(() => permitReopen(launch));
  pass(() => permitReopen({ ...launch, terminalHandoff: undefined }, true));
  reject(() => permitReopen({ ...launch, retiredJournal: undefined }, true));
  reject(() => permitReopen({ ...launch, status: "failed-or-unknown" }, true));
  pass(() =>
    assert.equal(
      freshChatRootPath("/chat", { backendGeneration: "generation" }),
      path.join("/chat", `fresh-${hash("generation")}`, "chat"),
    ),
  );
  reject(() => freshChatRootPath("/chat", null));
  reject(() => freshChatRootPath("/chat", { backendGeneration: "" }));
  for (const status of [
    "launch-attempted",
    "ready",
    "quit-requested",
    "failed-or-unknown",
    "refused",
  ])
    reject(() => permitReopen({ ...launch, status }));
  for (const key of Object.keys(cleanup).filter((key) => key !== "siteClosed"))
    reject(() =>
      permitReopen({
        ...launch,
        cleanup: { ...cleanup, [key]: key === "signal" ? "SIGKILL" : null },
      }),
    );
  for (const key of ["quitReceipt", "retiredJournal", "terminalHandoff"])
    reject(() => permitReopen({ ...launch, [key]: undefined }));
  reject(() =>
    permitReopen({
      ...launch,
      terminalLedger: { ...ledger, attemptedSends: 1 },
    }),
  );
  readWitnessSelfTest(pass, reject);
  settingsWitnessSelfTest(pass, reject, readCanary.relativePath);
  pass(() =>
    assert.equal(
      selection(["--read-discard", "--reopen", ...packageArgs]).readDiscard,
      true,
    ),
  );
  pass(() => assert.equal(selection(args).readDiscard, false));
  reject(() => selection(["--read-discard", ...packageArgs]));
  reject(() => selection(["--read-discard", "--reopen", ...args]));
  reject(() =>
    selection(["--read-discard", "--read-discard", "--reopen", ...packageArgs]),
  );
  const snapshotChecksStart = checks;
  snapshotWitnessSelfTest(pass, reject);
  const snapshotArgs = [
    "--edit-snapshot",
    "--read-discard",
    "--reopen",
    ...packageArgs,
  ];
  pass(() => assert.equal(selection(snapshotArgs).editSnapshot, true));
  pass(() => assert.equal(selection(args).editSnapshot, false));
  pass(() =>
    assert.equal(
      selection(["--run-native", ...snapshotArgs]).mode,
      "--run-native",
    ),
  );
  for (const invalid of [
    ["--edit-snapshot", ...packageArgs],
    ["--edit-snapshot", "--reopen", ...packageArgs],
    ["--edit-snapshot", "--read-discard", ...packageArgs],
    ["--edit-snapshot", "--read-discard", "--reopen", ...args],
    ["--edit-snapshot", ...snapshotArgs],
  ])
    reject(() => selection(invalid));
  process.stdout.write(
    `Go startup harness browser-free contract checks: ${checks} passed (${checks - snapshotChecksStart} edit-snapshot); native NOT RUN\n`,
  );
}

async function main(args) {
  const selected = selection(args);
  const report = {
    contract,
    scenario: selected.windowCloseReopen
      ? contract.windowCloseReopen
      : selected.settingsIdleDelay
        ? contract.settingsIdleDelay
        : selected.editSnapshot
          ? `${contract.editSnapshot}; ${contract.readDiscard}`
          : selected.readDiscard
            ? contract.readDiscard
            : contract.scenario,
    missingWitnesses: selected.readDiscard
      ? contract.readDiscardLimits
      : contract.missingWitnesses,
    isolation: selected.readDiscard
      ? "Private disposable workspace/HOME/AppData with existing E2E dialog seams and all windows hidden/unfocused; Settings executor origin requires exact production-source review; no hermetic all-paths claim"
      : contract.isolation,
    selection: selected,
    status: "checking",
    nativeRun: false,
    snapshots: [],
    windows: [],
    cleanup: null,
    launches: [],
    journals: [],
    handoffs: [],
  };
  const output = path.join(root, "_output/evidence");
  await fs.mkdir(output, { recursive: true });
  const reportPath = path.join(output, `go-core-startup-${randomUUID()}.json`);
  const save = async () => {
    await fs.writeFile(reportPath, JSON.stringify(report, null, 2) + "\n", {
      mode: 0o600,
    });
  };
  try {
    report.harnessSource = sourceIdentity(root);
    assert.equal(
      report.harnessSource.dirty,
      false,
      "HARNESS_SOURCE_NOT_COMMITTED_EXACT",
    );
    report.harnessSHA = hash(await regular(fileURLToPath(import.meta.url)));
    report.readWitnessSourceSHA = hash(
      await regular(
        new URL("./fixtures/go-read-discard-witness.mjs", import.meta.url),
      ),
    );
    report.settingsWitnessSourceSHA = hash(
      await regular(
        new URL("./lib/computer-settings-witness.mjs", import.meta.url),
      ),
    );

    if (selected.editSnapshot) {
      report.snapshotWitnessSourceSHA = hash(
        await regular(
          new URL("./lib/settings-snapshot-witness.mjs", import.meta.url),
        ),
      );
      report.missingWitnesses = [
        ...report.missingWitnesses,
        ...snapshotLimits,
        "React guarded-edit Prepare/Cancel controls absent; actual edit UI remains a higher acceptance gate",
      ];
    }

    report.attestation = await attest(selected);
    if (selected.mode === "--check") report.status = "checked-native-not-run";
    else {
      report.nativeRun = true;
      await native(selected, report.attestation, report, save);
      const after = await attest(selected);
      assert.deepEqual(
        after,
        report.attestation,
        "ARTIFACT_CHANGED_DURING_NATIVE_RUN",
      );
      assert.deepEqual(
        sourceIdentity(root),
        report.harnessSource,
        "HARNESS_CHANGED_DURING_NATIVE_RUN",
      );

      report.status = selected.editSnapshot
        ? "passed-settings-edit-snapshot-and-read-discard-reopen-fixture-only"
        : selected.readDiscard
          ? "passed-read-preview-discard-reopen-fixture-readiness-only"
          : selected.reopen
            ? "passed-reopen-startup-zero-authority-only"
            : selected.windowCloseReopen
              ? "passed-hidden-window-close-reopen-zero-authority-and-confirmed-quit"
              : "passed-fresh-startup-zero-authority-only";
    }
  } catch (error) {
    report.status = "failed-or-unknown";
    report.error = String(error?.stack ?? error);
    throw error;
  } finally {
    await save();
    process.stdout.write(
      `Go startup evidence: ${reportPath} (${report.status})\n`,
    );
  }
}
const args = process.argv.slice(2);
if (args.length === 1 && args[0] === "--contract")
  process.stdout.write(JSON.stringify(contract, null, 2) + "\n");
else if (args.length === 1 && args[0] === "--self-test") selfTest();
else await main(args);
