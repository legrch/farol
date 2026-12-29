import {
  testUserDataLeaf,
  desktopIdentity as harnessDesktopIdentity,
} from "../../tooling/harness-identity.ts";
import assert from "node:assert/strict";
import { runtimeProcessSnapshots } from "./runtime-process.mjs";
import { spawn, spawnSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import fsSync from "node:fs";
import { once } from "node:events";
import fs from "node:fs/promises";

import os from "node:os";
import path from "node:path";
import { performance } from "node:perf_hooks";
import { _electron as electron } from "playwright-core";
import { treeDigest } from "../../tooling/artifact-digest.mjs";
import { openEvidenceAttempt } from "../../tooling/evidence-attempt.mjs";
import { processTable } from "../../tooling/evidence-observe.mjs";
import { createPhaseRecorder } from "./await-phases.mjs";
import {
  blockingObservations as blockingObservationsOf,
  laneContract,
  missingCases,
} from "../../tooling/evidence-cases.mjs";
import {
  assertBuildIdentity,
  createBuildIdentity,
} from "../../tooling/build-identity-contract.mjs";

import { sourceIdentity } from "../../tooling/source-identity.mjs";
import { parseQuitReceipt } from "../../apps/desktop/quit/receipt.ts";
import { runBoundedProcess } from "./bounded-process.mjs";
import { qualifyGoBuild } from "./qualified-go-build.mjs";
import { packageLayout } from "../../tooling/package-layout.mjs";
import { parseOwnerLaunchResult } from "../../tooling/owner-launch-result.mjs";

import { createRequire } from "node:module";
import {
  createSelection,
  isSegmentSelected,
} from "../../tooling/e2e-selection.mjs";

const root = process.cwd();
// Profile admission and cleanup must use the same physical temporary root.
const temporaryRoot = await fs.realpath(os.tmpdir());
const development = process.argv.includes("--development");

const selection = createSelection(process.argv);
for (const argument of process.argv.slice(2)) {
  assert.ok(
    argument === "--development" || argument.startsWith("--only="),
    "E2E_UNKNOWN_OPTION:" + argument,
  );
}
const selectionActive = selection !== null;
const segmentSelected = (name) => isSegmentSelected(selection, name);
const evidenceLane = development ? "development-build" : "sealed-package";
const evidenceLaneRoot = path.join(
  root,
  development ? "_output/evidence/e2e-dev" : "_output/evidence/e2e",
);
const metadataPath = path.join(root, "_output/package/artifact.json");
const canonicalPackagePath = path.join(
  root,
  `_output/package/${harnessDesktopIdentity("preview", "/").applicationName}.app`,
);
const vendorElectron = createRequire(import.meta.url)("electron");

function verifyArtifact(candidateMetadataPath, candidateAppPath = null) {
  const arguments_ = [
    path.join(root, "tooling/verify-package.mjs"),
    "--artifact",
    candidateMetadataPath,
  ];
  if (candidateAppPath) arguments_.push("--app", candidateAppPath);
  return spawnSync(process.execPath, arguments_, {
    cwd: root,
    encoding: "utf8",
  });
}

const expectedSource = sourceIdentity(root);
assert.equal(expectedSource.dirty, false, "E2E_SOURCE_NOT_HEAD_EXACT");
let artifact;
let buildIdentity;
let appPath;
let executable;
let launchPrefix = [];
if (development) {
  const buildRoot = path.join(root, "_output/build/app");
  const qualified = await qualifyGoBuild(buildRoot, expectedSource);
  const build = qualified.manifest;
  buildIdentity = qualified.identity;
  artifact = {
    artifactSha256: await treeDigest(buildRoot),
    sourceCommit: build.sourceCommit,
    sourceTreeDigest: build.sourceTreeDigest,
    sourceDirty: build.dirty,
    buildId: buildIdentity.buildId,
    builtAt: buildIdentity.builtAt,
  };
  appPath = path.join(root, "node_modules/electron/dist/Electron.app");
  executable = path.join(appPath, "Contents/MacOS/Electron");
  launchPrefix = [path.join(buildRoot, "main.cjs")];
} else {
  artifact = JSON.parse(await fs.readFile(metadataPath, "utf8"));
  const verifiedArtifact = verifyArtifact(metadataPath);
  assert.equal(
    verifiedArtifact.status,
    0,
    `${verifiedArtifact.stdout}${verifiedArtifact.stderr}`,
  );
  assert.equal(artifact.sourceDirty, false, "E2E_DIRTY_ARTIFACT");
  assert.equal(artifact.sourceCommit, expectedSource.commit);
  assert.equal(artifact.sourceTreeDigest, expectedSource.treeDigest);
  assert.equal(artifact.artifactPath, canonicalPackagePath);
  appPath = canonicalPackagePath;
  buildIdentity = assertBuildIdentity(
    JSON.parse(
      await fs.readFile(
        path.join(appPath, "Contents/Resources/app/build-identity.json"),
        "utf8",
      ),
    ),
  );
  assert.equal(artifact.buildId, buildIdentity.buildId);
  assert.equal(artifact.builtAt, buildIdentity.builtAt);
  executable = path.join(
    appPath,
    `Contents/MacOS/${harnessDesktopIdentity("preview", "/").applicationName}`,
  );
}

// Every run writes into its own immutable attempt directory under the lane
// root; a later or crashed run never removes an earlier run's evidence.
// Who else is watching this lane when it starts. An effect observer is a
// separate process the contour starts, so the runner cannot be told about
// it — but it can look, once, and record what it saw. An observer that
// exits 143 without a receipt is then attributable to a pid that was
// demonstrably attached at this moment, instead of to an assumption.
function attachedObservers() {
  try {
    return processTable()
      .split("\n")
      .filter((line) => /evidence-observe\.mjs/u.test(line))
      .map((line) => {
        const match = /^\s*(\d+)\s+(.*)$/u.exec(line);
        return {
          pid: match ? Number(match[1]) : null,
          command: (match ? match[2] : line).slice(0, 240),
        };
      });
  } catch (error) {
    return [{ pid: null, command: `UNREADABLE:${error?.code ?? "error"}` }];
  }
}
const observersAtStart = attachedObservers();
const evidenceAttempt = await openEvidenceAttempt(evidenceLaneRoot, {
  lane: evidenceLane,
  input: {
    runner: { pid: process.pid, ppid: process.ppid },
    observers: observersAtStart,
    sourceCommit: artifact.sourceCommit,
    sourceTreeDigest: artifact.sourceTreeDigest,
    sourceDirty: artifact.sourceDirty,
    artifactSha256: artifact.artifactSha256,
    buildId: artifact.buildId,
    builtAt: artifact.builtAt,
    // A selected run is only partial, and `report.json` — where the
    // selection is recorded in full — is written at the very end.  A run
    // that crashes first would leave receipts indistinguishable from a
    // failed full lane, which is the one reading the SELECTED status exists
    // to prevent.  The attempt's input is written when it opens, so putting
    // the selection here makes it survive any later failure.  Extra input
    // keys are inert to the rebind, which matches only on the subject's own.
    ...(selection ? { selection } : {}),
  },
});
evidenceAttempt.installProcessHandlers();
const evidenceRoot = evidenceAttempt.directory;

// Each launch and close phase has its own outer deadline.
const LAUNCH_PHASE_BUDGET_MS = 60_000;
const CLOSE_PHASE_BUDGET_MS = 60_000;
const phaseLogPath = path.join(evidenceRoot, "phase.log");
const phases = createPhaseRecorder({
  sink: (line) => {
    process.stdout.write(`${line}\n`);
    fsSync.appendFileSync(phaseLogPath, `${line}\n`, { mode: 0o600 });
  },
});
evidenceAttempt.trackPhases(() => phases.snapshot());
phases.note(
  "attempt.observers",
  JSON.stringify({ attempt: evidenceAttempt.attemptId, observersAtStart }),
);

const cases = [];
const skippedCases = [];
const blockedCases = [];
// An application that is already gone cannot answer for its window.  That is
// a different failure from a window in the wrong place and must not be
// reported as one, nor be allowed to replace the real first failure by
// throwing out of a `finally`.  Each one is recorded with the case that owned
// the instance, so "the product exited early" stays distinguishable from "the
// harness raced its own close".
const harnessObservations = [];
// The runner accumulates its case list as it goes and only serialises it at
// the very end.  A late exception therefore used to produce a terminal
// receipt with no cases at all, losing every journey the run had actually
// driven.  The attempt reads the live lists instead, so an interrupted run
// still reports what it executed.
evidenceAttempt.trackRecords(() => ({
  cases,
  blockedCases,
  skippedCases,
}));
let quitProofs = 0;
if (development) {
  cases.push("development-build-identity");
} else {
  const corruptRoot = await fs.mkdtemp(
    path.join(temporaryRoot, "farol-corruption-"),
  );
  try {
    const malformedMetadata = path.join(corruptRoot, "malformed-artifact.json");
    await fs.writeFile(
      malformedMetadata,
      `${JSON.stringify({ ...artifact, schema: 999 })}\n`,
    );
    const malformed = verifyArtifact(malformedMetadata);
    assert.notEqual(malformed.status, 0);
    assert.match(
      `${malformed.stdout}${malformed.stderr}`,
      /PACKAGE_MANIFEST_SCHEMA_INVALID/u,
    );
    cases.push("malformed-artifact-rejected");

    const tamperedApp = path.join(
      corruptRoot,
      packageLayout(artifact.schema).appName,
    );
    const cloned = spawnSync("/bin/cp", ["-cR", appPath, tamperedApp], {
      encoding: "utf8",
    });
    assert.equal(cloned.status, 0, `${cloned.stdout}${cloned.stderr}`);
    const copied = verifyArtifact(metadataPath, tamperedApp);
    assert.equal(copied.status, 0, `${copied.stdout}${copied.stderr}`);
    cases.push("copied-destination-verified");

    const rewrittenIdentityRoot = path.join(
      corruptRoot,
      "rewritten-build-identity",
    );
    await fs.mkdir(rewrittenIdentityRoot);
    const rewrittenIdentityApp = path.join(
      rewrittenIdentityRoot,
      packageLayout(artifact.schema).appName,
    );
    const identityClone = spawnSync(
      "/bin/cp",
      ["-cR", appPath, rewrittenIdentityApp],
      { encoding: "utf8" },
    );
    assert.equal(
      identityClone.status,
      0,
      `${identityClone.stdout}${identityClone.stderr}`,
    );
    const rewrittenResources = path.join(
      rewrittenIdentityApp,
      "Contents/Resources/app",
    );
    const rewrittenIdentity = createBuildIdentity({
      ...buildIdentity,
      builtAt: new Date(
        Date.parse(buildIdentity.builtAt) + 60_000,
      ).toISOString(),
    });
    const rewrittenIdentityBytes = Buffer.from(
      `${JSON.stringify(rewrittenIdentity, null, 2)}\n`,
    );
    await fs.writeFile(
      path.join(rewrittenResources, "build-identity.json"),
      rewrittenIdentityBytes,
    );
    const rewrittenManifestPath = path.join(
      rewrittenResources,
      "build-manifest.json",
    );
    const rewrittenManifest = JSON.parse(
      await fs.readFile(rewrittenManifestPath, "utf8"),
    );
    rewrittenManifest.buildId = rewrittenIdentity.buildId;
    rewrittenManifest.builtAt = rewrittenIdentity.builtAt;
    rewrittenManifest.entrySha256["build-identity.json"] = createHash("sha256")
      .update(rewrittenIdentityBytes)
      .digest("hex");
    await fs.writeFile(
      rewrittenManifestPath,
      `${JSON.stringify(rewrittenManifest, null, 2)}\n`,
    );
    const rewrittenIdentityMetadata = path.join(
      corruptRoot,
      "rewritten-build-identity-artifact.json",
    );
    await fs.writeFile(
      rewrittenIdentityMetadata,
      `${JSON.stringify({
        ...artifact,
        artifactSha256: await treeDigest(rewrittenIdentityApp),
      })}\n`,
    );
    const rewrittenIdentityResult = verifyArtifact(
      rewrittenIdentityMetadata,
      rewrittenIdentityApp,
    );
    assert.notEqual(rewrittenIdentityResult.status, 0);
    // Core-enabled layouts audit the unchanged core build ID before comparing
    // the rewritten identity with the outer package metadata.
    assert.match(
      `${rewrittenIdentityResult.stdout}${rewrittenIdentityResult.stderr}`,
      packageLayout(artifact.schema).core
        ? /GO_CORE_ARTIFACT_INVALID/u
        : /PACKAGE_BUILD_IDENTITY_MISMATCH/u,
    );
    cases.push("rewritten-build-identity-rejected");

    const redirectedMetadata = path.join(
      corruptRoot,
      "redirected-artifact.json",
    );
    await fs.writeFile(
      redirectedMetadata,
      `${JSON.stringify({ ...artifact, artifactPath: tamperedApp })}\n`,
    );
    const redirected = verifyArtifact(redirectedMetadata);
    assert.notEqual(redirected.status, 0);
    assert.match(
      `${redirected.stdout}${redirected.stderr}`,
      /PACKAGE_ARTIFACT_PATH_INVALID/u,
    );
    cases.push("manifest-redirected-artifact-rejected");
    await fs.appendFile(
      path.join(tamperedApp, "Contents/Resources/app/shell.html"),
      "\n<!-- deterministic tamper probe -->\n",
    );
    const tampered = verifyArtifact(metadataPath, tamperedApp);
    assert.notEqual(tampered.status, 0);
    assert.match(
      `${tampered.stdout}${tampered.stderr}`,
      /PACKAGE_DIGEST_MISMATCH/u,
    );
    cases.push("tampered-artifact-rejected");

    const extraResourceRoot = path.join(corruptRoot, "extra-resource");
    await fs.mkdir(extraResourceRoot);
    const extraResourceApp = path.join(
      extraResourceRoot,
      packageLayout(artifact.schema).appName,
    );
    const resourceClone = spawnSync(
      "/bin/cp",
      ["-cR", appPath, extraResourceApp],
      { encoding: "utf8" },
    );
    assert.equal(
      resourceClone.status,
      0,
      `${resourceClone.stdout}${resourceClone.stderr}`,
    );
    await fs.writeFile(
      path.join(
        extraResourceApp,
        "Contents/Resources/app/legacy-private-state.json",
      ),
      "{}\n",
    );
    const extraResourceMetadata = path.join(
      corruptRoot,
      "extra-resource-artifact.json",
    );
    await fs.writeFile(
      extraResourceMetadata,
      `${JSON.stringify({
        ...artifact,
        artifactSha256: await treeDigest(extraResourceApp),
      })}\n`,
    );
    const extraResource = verifyArtifact(
      extraResourceMetadata,
      extraResourceApp,
    );
    assert.notEqual(extraResource.status, 0);
    assert.match(
      `${extraResource.stdout}${extraResource.stderr}`,
      /PACKAGE_RESOURCE_SET_INVALID/u,
    );
    cases.push("legacy-private-resource-rejected");

    const wrongHelperRoot = path.join(corruptRoot, "wrong-helper");
    await fs.mkdir(wrongHelperRoot);
    const wrongHelperApp = path.join(
      wrongHelperRoot,
      packageLayout(artifact.schema).appName,
    );
    const helperClone = spawnSync("/bin/cp", ["-cR", appPath, wrongHelperApp], {
      encoding: "utf8",
    });
    assert.equal(
      helperClone.status,
      0,
      `${helperClone.stdout}${helperClone.stderr}`,
    );
    const helperPlist = path.join(
      wrongHelperApp,
      "Contents/Frameworks/Electron Runtime.app/Contents/Frameworks/Electron Helper (Renderer).app/Contents/Info.plist",
    );
    const changedHelper = spawnSync(
      "/usr/libexec/PlistBuddy",
      [
        "-c",
        "Set :CFBundleIdentifier io.github.legrch.farol.foreign",
        helperPlist,
      ],
      { encoding: "utf8" },
    );
    assert.equal(
      changedHelper.status,
      0,
      `${changedHelper.stdout}${changedHelper.stderr}`,
    );
    const wrongHelperMetadata = path.join(
      corruptRoot,
      "wrong-helper-artifact.json",
    );
    await fs.writeFile(
      wrongHelperMetadata,
      `${JSON.stringify({
        ...artifact,
        artifactSha256: await treeDigest(wrongHelperApp),
      })}\n`,
    );
    const wrongHelper = verifyArtifact(wrongHelperMetadata, wrongHelperApp);
    assert.notEqual(wrongHelper.status, 0);
    assert.match(
      `${wrongHelper.stdout}${wrongHelper.stderr}`,
      /PACKAGE_RUNTIME_HELPER_BUNDLE_MISMATCH/u,
    );
    cases.push("wrong-helper-bundle-rejected");

    const wrongLauncherRoot = path.join(corruptRoot, "wrong-launcher");
    await fs.mkdir(wrongLauncherRoot);
    const wrongLauncherApp = path.join(
      wrongLauncherRoot,
      packageLayout(artifact.schema).appName,
    );
    const launcherClone = spawnSync(
      "/bin/cp",
      ["-cR", appPath, wrongLauncherApp],
      { encoding: "utf8" },
    );
    assert.equal(
      launcherClone.status,
      0,
      `${launcherClone.stdout}${launcherClone.stderr}`,
    );
    await fs.appendFile(
      path.join(
        wrongLauncherApp,
        `Contents/MacOS/${harnessDesktopIdentity("preview", "/").applicationName}`,
      ),
      "\n# deterministic tamper probe\n",
    );
    const wrongLauncherMetadata = path.join(
      corruptRoot,
      "wrong-launcher-artifact.json",
    );
    await fs.writeFile(
      wrongLauncherMetadata,
      `${JSON.stringify({
        ...artifact,
        artifactSha256: await treeDigest(wrongLauncherApp),
      })}\n`,
    );
    const wrongLauncher = verifyArtifact(
      wrongLauncherMetadata,
      wrongLauncherApp,
    );
    assert.notEqual(wrongLauncher.status, 0);
    assert.match(
      `${wrongLauncher.stdout}${wrongLauncher.stderr}`,
      /PACKAGE_LAUNCHER_INVALID/u,
    );
    cases.push("tampered-launcher-rejected");

    const wrongRuntimeRoot = path.join(corruptRoot, "wrong-runtime");
    await fs.mkdir(wrongRuntimeRoot);
    const wrongRuntimeApp = path.join(
      wrongRuntimeRoot,
      packageLayout(artifact.schema).appName,
    );
    const runtimeClone = spawnSync(
      "/bin/cp",
      ["-cR", appPath, wrongRuntimeApp],
      { encoding: "utf8" },
    );
    assert.equal(
      runtimeClone.status,
      0,
      `${runtimeClone.stdout}${runtimeClone.stderr}`,
    );
    await fs.appendFile(
      path.join(
        wrongRuntimeApp,
        "Contents/Frameworks/Electron Runtime.app/Contents/Resources/default_app.asar",
      ),
      "\ndeterministic tamper probe\n",
    );
    const wrongRuntimeMetadata = path.join(
      corruptRoot,
      "wrong-runtime-artifact.json",
    );
    await fs.writeFile(
      wrongRuntimeMetadata,
      `${JSON.stringify({
        ...artifact,
        artifactSha256: await treeDigest(wrongRuntimeApp),
      })}\n`,
    );
    const wrongRuntime = verifyArtifact(wrongRuntimeMetadata, wrongRuntimeApp);
    assert.notEqual(wrongRuntime.status, 0);
    assert.match(
      `${wrongRuntime.stdout}${wrongRuntime.stderr}`,
      /PACKAGE_RUNTIME_DIGEST_MISMATCH/u,
    );
    cases.push("tampered-runtime-rejected");
  } finally {
    const real = path.resolve(corruptRoot);
    assert.ok(real.startsWith(`${temporaryRoot}${path.sep}farol-corruption-`));
    await fs.rm(real, { recursive: true, force: true });
  }
}

async function inspectWindowPresentation(application) {
  return application.evaluate(({ app, BrowserWindow, screen }) => {
    const targetWindow = BrowserWindow.getAllWindows().find((candidate) => {
      const url = candidate.webContents.getURL();
      return url === new URL("shell.html", `file://${app.getAppPath()}/`).href;
    });
    if (!targetWindow) {
      const windows = BrowserWindow.getAllWindows().map((candidate) => ({
        title: candidate.getTitle(),
        url: candidate.webContents.getURL(),
      }));
      throw new Error("E2E_WINDOW_MISSING:" + JSON.stringify(windows));
    }
    const bounds = targetWindow.getBounds();
    const primary = screen.getPrimaryDisplay();
    const selected = screen.getDisplayMatching(bounds);
    const displays = screen.getAllDisplays().map((display) => ({
      id: display.id,
      internal: display.internal,
      primary: display.id === primary.id,
      workArea: display.workArea,
    }));
    return {
      mode:
        process.argv
          .find((argument) => argument.startsWith("--preview-window-mode="))
          ?.slice("--preview-window-mode=".length) ?? "default",
      visible: targetWindow.isVisible(),
      focused: targetWindow.isFocused(),
      taskViewCount: targetWindow.contentView.children.filter(
        (view) => "webContents" in view,
      ).length,
      bounds,
      display: {
        id: selected.id,
        internal: selected.internal,
        primary: selected.id === primary.id,
        selection:
          selected.id !== primary.id
            ? selected.internal
              ? "non-primary-internal"
              : "non-primary"
            : "owner-allowed-primary",
        workArea: selected.workArea,
      },
      displays,
    };
  });
}
async function waitForWindowPresentation(
  application,
  windowMode,
  expectedTaskViewCount = 0,
) {
  let last = null;
  for (let attempt = 0; attempt < 100; attempt += 1) {
    last = await inspectWindowPresentation(application);
    if (last.taskViewCount === expectedTaskViewCount) {
      await new Promise((resolve) => setTimeout(resolve, 50));
      last = await inspectWindowPresentation(application);
      assert.equal(last.visible, false);
      assert.equal(last.mode, windowMode);
      return last;
    }
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
  const taskViews = await application.evaluate(({ BrowserWindow }) => {
    const shell = BrowserWindow.getAllWindows().find((candidate) => {
      const url = candidate.webContents.getURL();
      return url.startsWith("file:") && url.endsWith("/shell.html");
    });
    return (shell?.contentView.children ?? [])
      .filter((view) => "webContents" in view)
      .map((view) => ({
        title: view.webContents.getTitle(),
        url: view.webContents.getURL(),
        visible: view.getVisible(),
        bounds: view.getBounds(),
      }));
  });
  throw new Error(
    "E2E_WINDOW_PRESENTATION_TIMEOUT:" +
      windowMode +
      ":" +
      JSON.stringify({ last, taskViews }),
  );
}

async function isolatedProfileEnvironment(isolatedHome) {
  const isolatedAppData = path.join(isolatedHome, "farol-e2e-app-data");
  await fs.mkdir(isolatedAppData, { recursive: true, mode: 0o700 });
  const e2eRootProof = randomUUID();
  await fs.writeFile(path.join(isolatedHome, ".farol-e2e-root"), e2eRootProof, {
    mode: 0o600,
  });
  return {
    isolatedAppData,
    environment: {
      FAROL_E2E: "1",
      FAROL_E2E_APP_DATA: isolatedAppData,
      FAROL_E2E_TEST_ROOT: isolatedHome,
      FAROL_E2E_TEST_PROOF: e2eRootProof,
    },
  };
}

async function launch(mode = "ordinary", options = {}) {
  const windowMode = "hidden";
  const isolatedHome = await fs.realpath(
    await fs.mkdtemp(path.join(temporaryRoot, "farol-e2e-home-")),
  );
  const profile = await isolatedProfileEnvironment(isolatedHome);
  const isolatedAppData = profile.isolatedAppData;
  const userData = path.join(isolatedHome, testUserDataLeaf);
  if (options.seedUnheldExecutionFence === true) {
    // The execution fence directory as a regular file: `reconcile()`'s
    // `readdir` rejects with ENOTDIR (not ENOENT, so recovery does not treat
    // it as an absent, admitting fence) and the sentinel `raise()`'s
    // `mkdir(..., { recursive: true })` cannot create a directory where a
    // file already exists. Both fail, so recovery holds no record at all.
    const launchRoot = path.join(
      userData,
      "farol-state",
      "secure-mcp-connector",
      "computer-authority",
    );
    await fs.mkdir(launchRoot, { recursive: true, mode: 0o700 });
    await fs.writeFile(
      path.join(launchRoot, "execution-fence"),
      "not-a-directory\n",
      { mode: 0o600 },
    );
  }
  const launchArgs = [
    ...launchPrefix,
    ...(mode === "demo" ? ["--demo"] : []),
    `--user-data-dir=${userData}`,
    `--preview-window-mode=${windowMode}`,
  ];
  const launchEnvironment = {
    ...profile.environment,
    HOME: isolatedHome,
    LANG: "en_US.UTF-8",
    PATH: "/usr/bin:/bin:/usr/sbin:/sbin",
    TMPDIR: temporaryRoot,
  };
  // Each awaited boundary of this instance's start, named with the instance
  // it belongs to. A stall inside any of them now rejects with its own name
  // instead of leaving the lane silent.
  const label = `launch[${mode}/${windowMode}]`;
  // A launch that missed its budget can still hand over a live application
  // afterwards. Starting the next instance on top of one is how a lane ends
  // up with two applications against one profile, so this waits for every
  // late result to be released and refuses to start on a held one.
  const held = await phases.drainLateResults();
  assert.deepEqual(
    held.map((entry) => `${entry.name}:${entry.state}`),
    [],
    "E2E_LATE_RESOURCE_STILL_HELD",
  );
  const application = await phases.step(
    `${label}.electron.launch`,
    LAUNCH_PHASE_BUDGET_MS,
    () =>
      electron.launch({
        executablePath: executable,
        args: launchArgs,
        env: launchEnvironment,
        timeout: 15_000,
      }),
    // Playwright's electron.launch takes no abort signal, so the only way to
    // release a late application is to close the one this boundary produced.
    { dispose: (late) => late.close() },
  );
  const window = await phases.step(
    `${label}.firstWindow`,
    LAUNCH_PHASE_BUDGET_MS,
    () => application.firstWindow({ timeout: 15_000 }),
  );
  await phases.step(`${label}.shellReady`, LAUNCH_PHASE_BUDGET_MS, () =>
    waitForShellReady(window),
  );

  if (mode === "demo") {
    await phases.step(`${label}.demoViews`, LAUNCH_PHASE_BUDGET_MS, () =>
      waitForDemoViews({ application, window }),
    );
  }
  const presentation = await phases.step(
    `${label}.presentation`,
    LAUNCH_PHASE_BUDGET_MS,
    () => waitForWindowPresentation(application, windowMode),
  );
  // A hidden renderer and its runtime can be ready before createWindow's
  // remaining startup work installs the Quit drain. A normal owner window
  // is revealed at the end of that work; hidden presentation alone is not
  // the same startup boundary. Require this exact disposable generation's
  // final startup token before returning an application that callers may Quit.
  await phases.step(
    `${label}.startupComplete`,
    LAUNCH_PHASE_BUDGET_MS,
    async () => {
      const deadline = Date.now() + LAUNCH_PHASE_BUDGET_MS - 1_000;
      let lastStage = "absent";
      while (Date.now() < deadline) {
        lastStage = await fs
          .readFile(path.join(isolatedHome, ".farol-startup-stage"), "utf8")
          .then((value) => value.trim())
          .catch((error) =>
            error?.code === "ENOENT" ? "absent" : "unreadable",
          );
        if (lastStage === "startup-complete") return;
        await new Promise((resolve) => setTimeout(resolve, 25));
      }
      throw new Error(`E2E_PRIMARY_STARTUP_INCOMPLETE:${lastStage}`);
    },
  );
  await assertNoRuntimeChild(application);
  return {
    application,
    ownedProcessGroup: captureOwnedProcessGroup(application.process().pid),
    window,
    isolatedHome,
    isolatedAppData,
    userData,
    windowMode,
    presentation,
    launchArgs,
    launchEnvironment,
  };
}

async function proveSecondLaunchDuringStartup() {
  const isolatedHome = await fs.realpath(
    await fs.mkdtemp(path.join(temporaryRoot, "farol-e2e-home-")),
  );
  const profile = await isolatedProfileEnvironment(isolatedHome);
  const userData = path.join(isolatedHome, testUserDataLeaf);
  const windowMode = "hidden";
  const launchArgs = [
    ...launchPrefix,
    "--demo",
    `--user-data-dir=${userData}`,
    `--preview-window-mode=${windowMode}`,
    "--preview-startup-delay-ms=5000",
  ];
  const launchEnvironment = {
    ...profile.environment,
    HOME: isolatedHome,
    LANG: "en_US.UTF-8",
    PATH: "/usr/bin:/bin:/usr/sbin:/sbin",
    TMPDIR: temporaryRoot,
  };
  const application = await electron.launch({
    executablePath: executable,
    args: launchArgs,
    env: launchEnvironment,
    timeout: 15_000,
  });
  // Keep only fixed, content-free startup tokens from the primary. A missing
  // second-instance acknowledgement otherwise hides whether the primary
  // failed before ready or stayed alive without handling the event.
  let primaryOutput = "";
  application.process().stderr?.on("data", (chunk) => {
    primaryOutput = `${primaryOutput}${String(chunk)}`.slice(-8_192);
  });
  const instance = {
    application,
    ownedProcessGroup: captureOwnedProcessGroup(application.process().pid),
    window: null,
    isolatedHome,
    userData,
    windowMode,
    launchArgs,
    launchEnvironment,
  };
  try {
    await phases.step(
      "startup-second-launch.awaitPrimaryDelay",
      60_000,
      async () => {
        const deadline = Date.now() + 55_000;
        let lastStage = "absent";
        while (Date.now() < deadline) {
          lastStage = await fs
            .readFile(path.join(isolatedHome, ".farol-startup-stage"), "utf8")
            .then(
              (value) =>
                /^(lock-primary|before-ready|ready|run-marker|before-delay|startup-complete)\n$/u.exec(
                  value,
                )?.[1] ?? "invalid",
            )
            .catch((error) =>
              error?.code === "ENOENT" ? "absent" : "unreadable",
            );
          if (lastStage === "before-delay") return;
          if (lastStage === "startup-complete")
            throw new Error("E2E_PRIMARY_DELAY_MISSED");
          await new Promise((resolve) => setTimeout(resolve, 50));
        }
        throw new Error(`E2E_PRIMARY_DELAY_NOT_REACHED:${lastStage}`);
      },
    );
    const startedAt = Date.now();
    const repeated = await phases.step(
      "startup-second-launch.repeatLaunch",
      LAUNCH_PHASE_BUDGET_MS,
      () =>
        runBoundedProcess(executable, launchArgs, {
          cwd: root,
          env: launchEnvironment,
          timeoutMs: 15_000,
        }),
    );
    assert.equal(
      repeated.status,
      0,
      `E2E_STARTUP_SECOND_LAUNCH_FAILED:${repeated.stdout}${repeated.stderr}`,
    );
    const secondLaunchOutput = `${repeated.stdout}${repeated.stderr}`;
    const secondLaunchResult = parseOwnerLaunchResult(secondLaunchOutput);
    if (secondLaunchResult !== "reopened") {
      // Only the product's fixed, content-free acknowledgement code is
      // retained. Full child output may include private filesystem paths.
      const acknowledgementCode =
        /FAROL_SECOND_INSTANCE_ACK_FAILED:([A-Za-z0-9:-]+)/u.exec(
          secondLaunchOutput,
        )?.[1] ?? "none";
      const startupFailure =
        /FAROL_STARTUP_FAILURE:([A-Z][A-Z0-9_]{2,63})/u.exec(
          primaryOutput,
        )?.[1] ?? "none";
      const primaryResult =
        /FAROL_SECOND_INSTANCE_RESULT:([a-z-]+)/u.exec(primaryOutput)?.[1] ??
        "none";
      const primaryAckFailure =
        /FAROL_SECOND_INSTANCE_ACK_FAILED:([A-Za-z0-9:-]+)/u.exec(
          primaryOutput,
        )?.[1] ?? "none";
      const primaryStage =
        [...primaryOutput.matchAll(/FAROL_STARTUP_STAGE:([a-z-]+)/gu)].at(
          -1,
        )?.[1] ?? "none";
      const secondaryStage =
        [...secondLaunchOutput.matchAll(/FAROL_STARTUP_STAGE:([a-z-]+)/gu)].at(
          -1,
        )?.[1] ?? "none";
      const persistedStage = await fs
        .readFile(path.join(isolatedHome, ".farol-startup-stage"), "utf8")
        .then(
          (value) =>
            /^(lock-primary|before-ready|ready|run-marker|before-delay|startup-complete)\n$/u.exec(
              value,
            )?.[1] ?? "invalid",
        )
        .catch((error) => (error?.code === "ENOENT" ? "absent" : "unreadable"));
      const runMarker = await fs
        .stat(path.join(userData, "farol-state", "running.json"))
        .then(() => "present")
        .catch((error) => (error?.code === "ENOENT" ? "absent" : "unreadable"));
      phases.note(
        "startup-second-launch.primary",
        `pid=${application.process().pid} exit=${application.process().exitCode ?? "running"} marker=${runMarker} result=${primaryResult} startup=${startupFailure} ack=${primaryAckFailure} stage=${primaryStage} persistedStage=${persistedStage} secondaryStage=${secondaryStage}`,
      );
      throw new Error(
        `E2E_STARTUP_SECOND_LAUNCH_RESULT:${secondLaunchResult ?? "missing"}:ack=${acknowledgementCode}:primary=${primaryResult}:startup=${startupFailure}:marker=${runMarker}:stage=${primaryStage}:persistedStage=${persistedStage}:secondaryStage=${secondaryStage}`,
      );
    }
    const readOrderStage = async (file, expected) => {
      const value = await fs.readFile(path.join(isolatedHome, file), "utf8");
      const match = new RegExp(`^${expected}:([0-9]+)\\n$`, "u").exec(value);
      assert.ok(match, `E2E_STARTUP_ORDER_STAGE_INVALID:${expected}`);
      return BigInt(match[1]);
    };
    const secondaryLockAt = await readOrderStage(
      ".farol-secondary-lock-stage",
      "lock-secondary",
    );
    const delayCompleteAt = await readOrderStage(
      ".farol-delay-complete-stage",
      "delay-complete",
    );
    assert.ok(
      secondaryLockAt < delayCompleteAt,
      "E2E_SECONDARY_LAUNCHED_AFTER_PRIMARY_DELAY",
    );
    assert.ok(Date.now() - startedAt >= 500, "E2E_STARTUP_REOPEN_DID_NOT_WAIT");
    instance.window = await phases.step(
      "startup-second-launch.firstWindow",
      LAUNCH_PHASE_BUDGET_MS,
      () => application.firstWindow({ timeout: 15_000 }),
    );
    await phases.step(
      "startup-second-launch.presentation",
      LAUNCH_PHASE_BUDGET_MS,
      () => waitForWindowPresentation(application, windowMode),
    );
    const bootstrap = await phases.step(
      "startup-second-launch.bootstrap",
      LAUNCH_PHASE_BUDGET_MS,
      () => instance.window.evaluate(() => window.farol.bootstrap()),
    );
    assert.equal(bootstrap.runtimeState, "ready");
    assert.equal(
      bootstrap.runtimeIdentity,
      harnessDesktopIdentity("preview", "/").runtimeIdentity,
    );
    await phases.step(
      "startup-second-launch.demoViews",
      LAUNCH_PHASE_BUDGET_MS,
      () => proveDemoViews(instance),
    );
    // The same views come back when a second launch reopens the closed window.
    await phases.step(
      "startup-second-launch.reopen",
      LAUNCH_PHASE_BUDGET_MS,
      async () => {
        await instance.window.close();
        await waitForWindowCount(application, 0);
        await assertNoRuntimeChild(application);
        const reopened = application.waitForEvent("window", {
          timeout: 15_000,
        });
        await repeatLaunch(instance);
        instance.window = await reopened;
        await waitForShellReady(instance.window);
        await proveDemoViews(instance);
        await waitForWindowPresentation(application, windowMode, 1);
        await assertNoRuntimeChild(application);
      },
    );
  } catch (error) {
    evidenceAttempt.recordFailure(
      "second-launch-startup",
      String(error?.message ?? error).split("\n", 1)[0],
    );
    throw error;
  } finally {
    if (instance.window) {
      await close(instance);
    } else {
      // A failed second-launch acknowledgement can leave the primary alive
      // before Playwright has a window handle. The saved, exact process group
      // includes its ordinary Electron helpers; losing the primary PID alone
      // would not prove that they stopped. This is failed-test cleanup, never
      // a graceful quit proof.
      await stopOwnedTestGroup(instance, "startup-second-launch.abort-unready");
      // Keep the disposable profile for diagnosis: a child that deliberately
      // detached from the group is not proved absent by group disappearance.
    }
  }
}

// A second launch of the same build: the primary reopens its window and
// acknowledges the launch, which then exits.
//
// Asynchronously on purpose. `spawnSync` blocks this process's event loop,
// and this process is the Playwright client the primary needs in order to
// finish creating a window. Blocked, the primary cannot publish its
// acknowledgement until the block ends, so the second launch waits out its
// whole ten-second deadline and exits 0 having been *refused*. The exit
// status alone cannot tell the two apart, so the result line is read too.
const SECOND_LAUNCH_DEADLINE_MS = 10_000;
async function repeatLaunch(instance) {
  const secondary = spawn(executable, instance.launchArgs, {
    cwd: root,
    env: instance.launchEnvironment,
    stdio: ["ignore", "pipe", "pipe"],
  });
  let stdout = "";
  let stderr = "";
  secondary.stdout.on("data", (chunk) => (stdout += String(chunk)));
  secondary.stderr.on("data", (chunk) => (stderr += String(chunk)));
  const started = performance.now();
  const deadline = setTimeout(() => {
    secondary.kill("SIGKILL");
  }, SECOND_LAUNCH_DEADLINE_MS);
  let exit;
  try {
    // The SIGKILL deadline above is unchanged and still fires first; this
    // budget only covers the case where the exit event itself never lands.
    exit = await phases.step(
      "repeatLaunch.secondaryExit",
      LAUNCH_PHASE_BUDGET_MS,
      () => once(secondary, "exit"),
    );
  } finally {
    clearTimeout(deadline);
  }
  const elapsed = performance.now() - started;
  const [status, signal] = exit;
  assert.equal(
    status,
    0,
    `E2E_SECOND_LAUNCH_FAILED:${signal ?? ""}:${stdout}${stderr}`,
  );
  const result = /FAROL_SECOND_INSTANCE_RESULT:(\S+)/u.exec(stderr)?.[1];
  assert.equal(result, "reopened", `E2E_SECOND_LAUNCH_NOT_REOPENED:${stderr}`);
  assert.ok(
    elapsed < 2_000,
    `E2E_SECOND_LAUNCH_SLOW:${Math.round(elapsed)}ms:${stderr}`,
  );
}

// Playwright's waitForFunction does not await a promise its predicate
// returns: an async predicate is truthy on its first evaluation, so such a
// wait ends whatever the state. A predicate that needs the page's async
// bridge is polled from here instead, and every evaluation is awaited.
async function waitForPageState(page, predicate, arg, options = {}) {
  const deadline = Date.now() + (options.timeout ?? 30_000);
  for (;;) {
    const result = await page.evaluate(predicate, arg);
    if (result) return result;
    if (Date.now() >= deadline) throw new Error("E2E_PAGE_STATE_TIMEOUT");
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
}

async function waitForWindowCount(application, count) {
  for (let attempt = 0; attempt < 100; attempt += 1) {
    const actual = await application.evaluate(
      ({ BrowserWindow }) => BrowserWindow.getAllWindows().length,
    );
    if (actual === count) return;
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
  throw new Error(`E2E_WINDOW_COUNT_TIMEOUT:${count}`);
}

async function startLegacyAppFixture() {
  const isolatedHome = await fs.mkdtemp(
    path.join(temporaryRoot, "farol-legacy-lifecycle-fixture-"),
  );
  const child = spawn(
    vendorElectron,
    [
      path.join(root, "tests/e2e/legacy-app.fixture.cjs"),
      `--user-data-dir=${path.join(isolatedHome, "user-data")}`,
    ],
    {
      env: {
        HOME: isolatedHome,
        LANG: "en_US.UTF-8",
        PATH: "/usr/bin:/bin:/usr/sbin:/sbin",
        TMPDIR: temporaryRoot,
      },
      stdio: ["ignore", "pipe", "pipe", "ipc"],
    },
  );
  const ready = await Promise.race([
    once(child, "message").then(([message]) => message),
    once(child, "exit").then(([code, signal]) => {
      throw new Error(`LEGACY_FIXTURE_EXITED:${code}:${signal}`);
    }),
    new Promise((_, reject) =>
      setTimeout(
        () => reject(new Error("LEGACY_FIXTURE_START_TIMEOUT")),
        10_000,
      ),
    ),
  ]);
  assert.deepEqual(
    { kind: ready.kind, pid: ready.pid },
    { kind: "legacy-fixture.ready", pid: child.pid },
  );
  assert.ok(Number.isSafeInteger(ready.port) && ready.port > 0);
  return { child, isolatedHome, port: ready.port };
}

async function probeLegacyAppFixture(fixture) {
  const response = await fetch(
    `http://127.0.0.1:${fixture.port}/synthetic/read`,
  );
  assert.equal(response.status, 200);
  assert.equal(await response.text(), "legacy-fixture-read-ok\n");
}

async function closeLegacyAppFixture(fixture) {
  fixture.child.send("shutdown");
  const [code, signal] = await once(fixture.child, "exit");
  assert.equal(signal, null);
  assert.equal(code, 0);
  const real = path.resolve(fixture.isolatedHome);
  assert.ok(
    real.startsWith(
      `${temporaryRoot}${path.sep}farol-legacy-lifecycle-fixture-`,
    ),
  );
  await fs.rm(real, { recursive: true, force: true });
}

// Playwright reports a vanished Electron target by message alone, while this
// runner reports a still-connected app whose owned shell already vanished as
// E2E_WINDOW_MISSING. Only these shapes mean the close inspection cannot run;
// anything else is a real harness or product error and still throws. The
// observation remains blocking, so recognizing it can never turn the lane
// green; it only keeps a finally block from masking the first failure.
const APPLICATION_ALREADY_GONE =
  /E2E_WINDOW_MISSING|has been closed|Target (page|browser|crashed)|Connection closed/u;

function recordClosedBeforeInspection(instance, stage, error) {
  const message = String(error?.message ?? error).split("\n", 1)[0];
  const owningCase = cases.at(-1) ?? null;
  harnessObservations.push({
    kind: "closed-before-inspection",
    stage,
    windowMode: instance.windowMode ?? null,
    mode: instance.mode ?? null,
    owningCase,
    caseCount: cases.length,
    message: message.slice(0, 200),
  });
  // The classification stays FAIL: an instance that died before its own close
  // could inspect it has not proved anything about quitting.
  evidenceAttempt.recordFailure(
    "close",
    `E2E_CLOSED_BEFORE_INSPECTION:${stage}:${owningCase ?? "no-case"}`,
  );
}

// Returns the value, or null once the application is gone — never a silent
// success.
async function ifApplicationLive(instance, stage, read) {
  try {
    return { value: await read() };
  } catch (error) {
    if (!APPLICATION_ALREADY_GONE.test(String(error?.message ?? error))) {
      throw error;
    }
    recordClosedBeforeInspection(instance, stage, error);
    return null;
  }
}

function captureOwnedProcessGroup(pid) {
  if (!Number.isSafeInteger(pid) || pid <= 1) return null;
  const probe = spawnSync("/bin/ps", ["-o", "pgid=", "-p", String(pid)], {
    encoding: "utf8",
    timeout: 3_000,
  });
  // Never signal an unverified group: it might contain the test runner or an
  // unrelated process. Electron is expected to be its own group leader.
  return probe.status === 0 && probe.stdout.trim() === String(pid) ? pid : null;
}

function ownedGroupAlive(groupId) {
  try {
    process.kill(-groupId, 0);
    return true;
  } catch (error) {
    if (error?.code === "ESRCH") return false;
    throw error;
  }
}

async function waitOwnedGroupGone(groupId) {
  for (let attempt = 0; attempt < 100; attempt += 1) {
    if (!ownedGroupAlive(groupId)) return true;
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  return !ownedGroupAlive(groupId);
}

async function waitOwnedPidGone(pid) {
  for (let attempt = 0; attempt < 100; attempt += 1) {
    try {
      process.kill(pid, 0);
    } catch (error) {
      if (error?.code === "ESRCH") return true;
      throw error;
    }
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  try {
    process.kill(pid, 0);
    return false;
  } catch (error) {
    if (error?.code === "ESRCH") return true;
    throw error;
  }
}

async function stopProfileBoundHelpers(instance, label) {
  const profile = instance.userData;
  if (
    typeof profile !== "string" ||
    !path
      .resolve(profile)
      .startsWith(`${temporaryRoot}${path.sep}farol-e2e-home-`)
  ) {
    throw new Error(`E2E_HELPER_PROFILE_UNVERIFIED:${label}`);
  }
  const table = spawnSync("/bin/ps", ["-axo", "uid=,pid=,command="], {
    encoding: "utf8",
    timeout: 3_000,
    maxBuffer: 16 * 1024 * 1024,
  });
  if (table.status !== 0) {
    throw new Error(`E2E_HELPER_PROCESS_TABLE_UNAVAILABLE:${label}`);
  }
  const marker = `--user-data-dir=${profile}`;
  const helpers = table.stdout
    .split("\n")
    .map((line) => /^\s*(\d+)\s+(\d+)\s+(.*)$/u.exec(line))
    .filter(
      (match) =>
        match &&
        Number(match[1]) === process.getuid() &&
        match[3].includes(marker) &&
        Number(match[2]) !== process.pid,
    )
    .map((match) => Number(match[2]));
  phases.note(`${label}.profileHelpers`, `count=${helpers.length}`);
  for (const pid of helpers) {
    if (await waitOwnedPidGone(pid)) continue;
    for (const signal of ["SIGTERM", "SIGKILL"]) {
      try {
        process.kill(pid, signal);
      } catch (error) {
        if (error?.code !== "ESRCH") throw error;
      }
      if (await waitOwnedPidGone(pid)) break;
    }
    assert.equal(
      await waitOwnedPidGone(pid),
      true,
      `E2E_PROFILE_HELPER_SURVIVED_ABORT:${pid}`,
    );
  }
  return helpers.length;
}

async function stopOwnedTestGroup(instance, label, knownPid = null) {
  const pid = knownPid ?? instance.application.process().pid;
  // A dead main PID may be reused. Only the group captured at launch is ours.
  const groupId = instance.ownedProcessGroup;
  if (groupId !== pid || !Number.isSafeInteger(groupId) || groupId <= 1) {
    evidenceAttempt.recordFailure(
      "cleanup",
      `E2E_OWNED_GROUP_UNVERIFIED:${label}`,
    );
    // The numerical PID can be stale after Playwright disconnects. Signal
    // only processes still tied to this disposable profile, then fail closed.
    await stopProfileBoundHelpers(instance, label);
    if (Number.isSafeInteger(pid) && pid > 1) {
      assert.equal(
        await waitOwnedPidGone(pid),
        true,
        `E2E_OWNED_MAIN_SURVIVED_ABORT:${label}`,
      );
    }
    throw new Error(`E2E_OWNED_GROUP_UNVERIFIED:${label}`);
  }
  phases.note(label, `group=${groupId}`);
  for (const signal of ["SIGTERM", "SIGKILL"]) {
    if (!ownedGroupAlive(groupId)) break;
    try {
      process.kill(-groupId, signal);
    } catch (error) {
      if (error?.code !== "ESRCH") throw error;
    }
    if (await waitOwnedGroupGone(groupId)) break;
  }
  assert.equal(
    ownedGroupAlive(groupId),
    false,
    `E2E_OWNED_GROUP_SURVIVED_ABORT:${label}`,
  );
  const escapedHelpers = await stopProfileBoundHelpers(instance, label);
  // phase.log survives a failing lane; the in-memory observation below is
  // only included if the runner reaches its final report.
  phases.note(`${label}.groupGone`, "detached=unverified");
  harnessObservations.push({
    kind: "test-process-cleanup",
    stage: label,
    groupCleanup: "confirmed",
    detachedCleanup: "unverified",
  });
  if (escapedHelpers > 0) {
    evidenceAttempt.recordFailure(
      "cleanup",
      `E2E_PROFILE_HELPER_ESCAPED_GROUP:${label}:${escapedHelpers}`,
    );
    throw new Error(`E2E_PROFILE_HELPER_ESCAPED_GROUP:${label}`);
  }
}

async function requestProductQuit(instance, expectedUnconfirmed = null) {
  const owned = instance.application.process();
  if (owned.exitCode !== null || owned.signalCode !== null) {
    throw new Error("E2E_PRODUCT_EXITED_BEFORE_QUIT_REQUEST");
  }
  const exited = once(owned, "exit");
  instance.quitRequestAt = Date.now();
  instance.quitRequestStatus = "pending";
  // Playwright's application.close() can leave a live Electron main without
  // reaching before-quit (and without a quit receipt). Request the same
  // app.quit() an owner uses, then require the exact owned PID to exit. A
  // transport rejection during a successful quit is not itself an outcome.
  void instance.application
    .evaluate(({ app }) => {
      const trace = { beforeQuit: 0, willQuit: 0, windowAllClosed: 0 };
      globalThis.__farolE2eQuitTrace = trace;
      app.on("before-quit", () => {
        trace.beforeQuit += 1;
      });
      app.on("will-quit", () => {
        trace.willQuit += 1;
      });
      app.on("window-all-closed", () => {
        trace.windowAllClosed += 1;
      });
      app.quit();
    })
    .then(
      () => {
        instance.quitRequestStatus = "accepted";
      },
      (error) => {
        const name = error instanceof Error ? error.name : "unknown";
        instance.quitRequestStatus = `rejected:${name.replace(/[^A-Za-z]/gu, "").slice(0, 48)}`;
      },
    );
  const [code, signal] = await exited;
  if (code !== 0 || signal !== null) {
    throw new Error(
      `E2E_PRODUCT_QUIT_NONZERO_EXIT:${code ?? "null"}:${signal ?? "null"}`,
    );
  }
  const stateRoot = path.join(instance.userData, "farol-state");
  let receiptText;
  try {
    receiptText = await fs.readFile(
      path.join(stateRoot, "last-quit.json"),
      "utf8",
    );
  } catch {
    throw new Error("E2E_PRODUCT_QUIT_RECEIPT_MISSING");
  }
  const parsed = parseQuitReceipt(receiptText);
  if (!parsed.ok) throw new Error(`E2E_PRODUCT_QUIT_RECEIPT_${parsed.reason}`);
  const receipt = parsed.receipt;
  if (
    Date.parse(receipt.at) < instance.quitRequestAt ||
    !Number.isFinite(Date.parse(receipt.at))
  ) {
    throw new Error("E2E_PRODUCT_QUIT_DRAIN_UNVERIFIED");
  }
  if (expectedUnconfirmed !== null) {
    assert.equal(receipt.drained, false, "E2E_EXPECTED_UNDRAINED_QUIT");
    assert.deepEqual(
      receipt.unconfirmed,
      expectedUnconfirmed,
      "E2E_UNCONFIRMED_CHILD_MISMATCH",
    );
    const marker = JSON.parse(
      await fs.readFile(path.join(stateRoot, "running.json"), "utf8"),
    );
    assert.equal(marker.pid, owned.pid, "E2E_UNDRAINED_MARKER_NOT_CURRENT");
    return;
  }
  if (receipt.drained !== true || receipt.unconfirmed.length !== 0) {
    throw new Error("E2E_PRODUCT_QUIT_DRAIN_UNVERIFIED");
  }
  const marker = await fs.lstat(path.join(stateRoot, "running.json")).then(
    () => "retained",
    (error) => (error?.code === "ENOENT" ? "absent" : "unverified"),
  );
  if (marker !== "absent")
    throw new Error(`E2E_PRODUCT_QUIT_MARKER_${marker.toUpperCase()}`);
}

async function close(instance, options = {}) {
  const expectedUnconfirmed = options.expectedUnconfirmed ?? null;
  const label = `close[${instance.windowMode ?? "unknown"}]`;
  let provedQuit = true;
  let inspected;
  if (instance.windowMode) {
    inspected = await phases.step(
      `${label}.windowPresentation`,
      CLOSE_PHASE_BUDGET_MS,
      () =>
        ifApplicationLive(instance, "window-presentation", () =>
          inspectWindowPresentation(instance.application),
        ),
    );
    if (inspected === null) {
      provedQuit = false;
    } else {
      assert.equal(inspected.value.mode, instance.windowMode);
      assert.equal(inspected.value.visible, false);
    }
  }
  const mainPid = instance.application.process().pid;
  const metrics = await phases.step(
    `${label}.runtimeProcesses`,
    CLOSE_PHASE_BUDGET_MS,
    () =>
      ifApplicationLive(instance, "runtime-processes", () =>
        runtimeProcessSnapshots(instance.application).then((rows) =>
          rows.map((row) => row.pid),
        ),
      ),
  );
  if (metrics === null) provedQuit = false;
  const runtimePids = metrics?.value ?? [];
  let closeReturnedAfterEarlyExit = false;
  // Confirm the exact owned PID first; an early exit stays a recorded
  // failure and never counts as a successful quit proof.
  let alreadyExited = false;
  if (inspected === null || metrics === null) {
    try {
      process.kill(mainPid, 0);
    } catch (error) {
      if (error?.code !== "ESRCH") throw error;
      alreadyExited = true;
    }
  }
  if (alreadyExited) {
    phases.note(`${label}.applicationAlreadyExited`, `pid=${mainPid}`);
  } else {
    try {
      const closed = await phases.step(
        `${label}.applicationClose`,
        CLOSE_PHASE_BUDGET_MS,
        () =>
          ifApplicationLive(instance, "application-close", () =>
            requestProductQuit(instance, expectedUnconfirmed),
          ),
      );
      if (closed === null) {
        provedQuit = false;
        closeReturnedAfterEarlyExit = true;
      }
      if (expectedUnconfirmed !== null) provedQuit = false;
    } catch (error) {
      evidenceAttempt.recordFailure(
        "close",
        String(error?.message ?? error).split("\n", 1)[0],
      );
      // Capture the exact owned main process before forced cleanup. A late
      // Playwright close result alone cannot tell whether the app remained
      // alive or the protocol wait stalled after an early process exit.
      let mainState;
      try {
        process.kill(mainPid, 0);
        mainState = "alive";
      } catch (probeError) {
        mainState = probeError?.code === "ESRCH" ? "gone" : "unverified";
      }
      let groupState = "unverified";
      if (instance.ownedProcessGroup === mainPid) {
        try {
          groupState = ownedGroupAlive(mainPid) ? "alive" : "gone";
        } catch {
          // Keep the original close failure as the first failure.
        }
      }
      const quitEvents =
        mainState === "alive"
          ? await Promise.race([
              instance.application
                .evaluate(({ BrowserWindow }) => ({
                  trace: globalThis.__farolE2eQuitTrace ?? null,
                  windowCount: BrowserWindow.getAllWindows().length,
                }))
                .catch(() => "unavailable"),
              new Promise((resolve) =>
                setTimeout(() => resolve("timeout"), 1_000),
              ),
            ])
          : "main-gone";
      phases.note(
        `${label}.preAbortState`,
        JSON.stringify({
          mainPid,
          mainState,
          groupState,
          quitRequestStatus: instance.quitRequestStatus ?? "not-requested",
          quitEvents,
          quitReceipt: await fs
            .access(
              path.join(instance.userData, "farol-state", "last-quit.json"),
            )
            .then(
              () => "present-unverified",
              (error) => (error?.code === "ENOENT" ? "absent" : "unverified"),
            ),
        }),
      );
      const cleanupFailures = [];
      try {
        if (mainState === "gone" && groupState === "gone") {
          phases.note(`${label}.abort-stalled-close`, "main-and-group-gone");
        } else {
          await stopOwnedTestGroup(
            instance,
            `${label}.abort-stalled-close`,
            mainPid,
          );
        }
      } catch (cleanupError) {
        cleanupFailures.push(cleanupError);
      }
      try {
        const escaped = await stopProfileBoundHelpers(instance, label);
        if (escaped > 0) {
          cleanupFailures.push(
            new Error(`E2E_PROFILE_HELPER_ESCAPED_GROUP:${label}:${escaped}`),
          );
        }
      } catch (cleanupError) {
        cleanupFailures.push(cleanupError);
      }
      for (const pid of runtimePids) {
        try {
          if (!(await waitOwnedPidGone(pid))) {
            cleanupFailures.push(
              new Error(`E2E_OWNED_UTILITY_SURVIVED_ABORT:${pid}`),
            );
          }
        } catch (cleanupError) {
          cleanupFailures.push(cleanupError);
        }
      }
      if (cleanupFailures.length > 0) {
        for (const failure of cleanupFailures) {
          evidenceAttempt.recordFailure(
            "cleanup",
            String(failure?.message ?? failure),
          );
        }
        throw new AggregateError(
          [error, ...cleanupFailures],
          `E2E_CLOSE_AND_CLEANUP_FAILED:${String(error?.message ?? error)}`,
        );
      }
      throw error;
    }
  }
  const groupId = instance.ownedProcessGroup;
  if (groupId !== mainPid || !Number.isSafeInteger(groupId)) {
    evidenceAttempt.recordFailure(
      "cleanup",
      `E2E_OWNED_GROUP_UNVERIFIED:${label}`,
    );
    throw new Error(`E2E_OWNED_GROUP_UNVERIFIED:${label}`);
  }
  const groupSurvivedQuit = !(await waitOwnedGroupGone(groupId));
  if (groupSurvivedQuit) {
    await stopOwnedTestGroup(instance, `${label}.abort-surviving-group`);
  }
  const exactPids = [mainPid, ...runtimePids].filter(
    (pid) => Number.isSafeInteger(pid) && pid > 0,
  );
  for (const pid of exactPids) {
    let alive = true;
    for (let attempt = 0; attempt < 100; attempt += 1) {
      try {
        process.kill(pid, 0);
      } catch (error) {
        if (error?.code === "ESRCH") {
          alive = false;
          break;
        }
        throw error;
      }
      await new Promise((resolve) => setTimeout(resolve, 10));
    }
    if (alive) {
      evidenceAttempt.recordFailure(
        "cleanup",
        `E2E_OWNED_PROCESS_SURVIVED_QUIT:${pid}`,
      );
      try {
        process.kill(pid, "SIGKILL");
      } catch (error) {
        if (error?.code !== "ESRCH") throw error;
      }
      assert.equal(
        await waitOwnedPidGone(pid),
        true,
        `E2E_OWNED_PROCESS_SURVIVED_ABORT:${pid}`,
      );
      throw new Error(`E2E_OWNED_PROCESS_SURVIVED_QUIT:${pid}`);
    }
  }
  if (groupSurvivedQuit) {
    throw new Error(`E2E_OWNED_GROUP_SURVIVED_QUIT:${groupId}`);
  }
  if (metrics === null) {
    evidenceAttempt.recordFailure(
      "cleanup",
      `E2E_RUNTIME_IDENTITIES_UNAVAILABLE:${label}`,
    );
    throw new Error(`E2E_RUNTIME_IDENTITIES_UNAVAILABLE:${label}`);
  }
  if (closeReturnedAfterEarlyExit) {
    phases.note(`${label}.profileRetained`, "early-exit-during-close");
  }
  // An application that had already exited leaves no processes behind either,
  // so its dead pids are not proof that quitting terminated them.
  if (provedQuit) quitProofs += 1;
  if (provedQuit) {
    const real = path.resolve(instance.isolatedHome);
    assert.ok(real.startsWith(`${temporaryRoot}${path.sep}farol-e2e-home-`));
    await fs.rm(real, { recursive: true, force: true });
  }
}
// A `--demo` view is a static synthetic page in a data URL, titled with its
// task's label. Only the view of the open task is attached to the window.
async function taskSurfaces(application) {
  return application.evaluate(async ({ app, BrowserWindow, webContents }) => {
    const views = webContents
      .getAllWebContents()
      .filter(
        (contents) =>
          contents.getURL().startsWith("data:text/html") &&
          contents.getURL().includes("Synthetic%20demo%20task."),
      );
    if (views.length === 0) return [];
    const shellUrl = new URL("shell.html", `file://${app.getAppPath()}/`).href;
    const shell = BrowserWindow.getAllWindows().find(
      (candidate) => candidate.webContents.getURL() === shellUrl,
    );
    const tasks = shell
      ? (await shell.webContents.executeJavaScript("window.farol.bootstrap()"))
          .tasks
      : [];
    const viewByContentsId = new Map(
      (shell?.contentView.children ?? [])
        .filter((view) => "webContents" in view)
        .map((view) => [view.webContents.id, view]),
    );
    return Promise.all(
      views.map(async (contents) => {
        const hostView = viewByContentsId.get(contents.id);
        const page = await contents.executeJavaScript(`({
          title: document.title,
          heading: document.querySelector("h1")?.textContent ?? ""
        })`);
        return {
          url: contents.getURL(),
          hostVisible: hostView?.getVisible() ?? false,
          state: {
            ...page,
            taskId: tasks.find((task) => task.label === page.title)?.taskId,
          },
        };
      }),
    );
  });
}

async function assertNoRuntimeChild(application) {
  assert.deepEqual(
    await runtimeProcessSnapshots(application),
    [],
    "E2E_RUNTIME_CHILD_PRESENT",
  );
}

// The React shell is up and the main process reports its runtime ready.
async function waitForShellReady(page) {
  await page.locator("#main-sidebar").waitFor({ state: "visible" });
  await waitForPageState(
    page,
    async () => (await window.farol.bootstrap()).runtimeState === "ready",
  );
}

// Every demo task has its one static view, named after it.
async function waitForDemoViews(instance) {
  const { demoMode, tasks } = await instance.window.evaluate(() =>
    window.farol.bootstrap(),
  );
  assert.equal(demoMode, true);
  assert.equal(tasks.length, 2);
  const expected = tasks
    .map(({ taskId, label }) => `${taskId} ${label}`)
    .sort();
  let seen = [];
  for (let attempt = 0; attempt < 200; attempt += 1) {
    seen = (await taskSurfaces(instance.application))
      .map(({ state }) => `${state.taskId} ${state.heading}`)
      .sort();
    if (seen.join("\n") === expected.join("\n")) return tasks;
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
  assert.deepEqual(seen, expected, "E2E_DEMO_VIEWS");
  return tasks;
}

// The owner reaches a task page through Find a page; only then is its view
// attached to the window, and it is the only one attached.
async function proveDemoViews(instance) {
  const page = instance.window;
  for (const task of await waitForDemoViews(instance)) {
    await page
      .getByRole("button", { name: "Find a page", exact: true })
      .click();
    await page
      .locator(".search-results")
      .getByRole("button", { name: task.label, exact: true })
      .click();
    await waitForTaskSurface(
      instance.application,
      task.taskId,
      (surface) => surface.hostVisible === true,
      `${task.taskId} shown`,
    );
    assert.deepEqual(
      (await taskSurfaces(instance.application))
        .filter((surface) => surface.hostVisible)
        .map((surface) => surface.state.taskId),
      [task.taskId],
    );
  }
}

async function waitForTaskSurface(application, taskId, predicate, message) {
  let last = [];
  for (let attempt = 0; attempt < 150; attempt += 1) {
    last = await taskSurfaces(application);
    const surface = last.find((candidate) => candidate.state.taskId === taskId);
    if (surface && predicate(surface)) return surface;
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  throw new Error(`E2E_SURFACE_TIMEOUT:${message}:${JSON.stringify(last)}`);
}
await proveSecondLaunchDuringStartup();
cases.push("second-launch-waits-for-complete-primary-startup");

const ordinary = await launch();
ordinaryStartupSegment: try {
  if (!segmentSelected("ordinary-startup")) break ordinaryStartupSegment;
  const ordinaryBootstrap = await ordinary.window.evaluate(() =>
    window.farol.bootstrap(),
  );
  assert.equal(ordinaryBootstrap.demoMode, false);
  assert.deepEqual(ordinaryBootstrap.tasks, []);
  assert.equal((await taskSurfaces(ordinary.application)).length, 0);
  cases.push("ordinary-launch-has-no-synthetic-tasks");
} finally {
  await close(ordinary);
}
const legacyFirst = await startLegacyAppFixture();
legacyStartOrderSegment: try {
  if (!segmentSelected("legacy-start-order")) break legacyStartOrderSegment;
  await probeLegacyAppFixture(legacyFirst);
  const nextAfterLegacy = await launch("demo");
  try {
    await probeLegacyAppFixture(legacyFirst);
  } finally {
    await close(nextAfterLegacy);
  }
  await probeLegacyAppFixture(legacyFirst);
  cases.push("isolated-start-order-legacy-then-next");

  const nextFirst = await launch("demo");
  let legacySecond = null;
  try {
    try {
      legacySecond = await startLegacyAppFixture();
      await probeLegacyAppFixture(legacySecond);
    } finally {
      await close(nextFirst);
    }
    // Quitting Farol leaves the other app serving.
    await probeLegacyAppFixture(legacySecond);
  } finally {
    if (legacySecond) await closeLegacyAppFixture(legacySecond);
  }
  cases.push("isolated-start-order-farol-then-legacy");
} finally {
  await closeLegacyAppFixture(legacyFirst);
}

// The "held:false desktop witness": at startup the engine's recovery (which
// reconciles and records the summary execution fence) runs before
// `installIpc()` installs the `connector.start` handler, so no request can reach the
// connector before recovery has already settled. A recovery that could hold
// no record at all — reconciliation failed and the sentinel could not be
// raised either — must refuse the real connector start before any connector
// effect; a healthy recovery must not be refused for that same reason.
async function readSummaryFenceRecovery(userData) {
  return JSON.parse(
    await fs.readFile(
      path.join(userData, "farol-state", "summary-fence-recovery.json"),
      "utf8",
    ),
  );
}

function secureMcpLaunchRootEntries(userData) {
  return fs.readdir(
    path.join(
      userData,
      "farol-state",
      "secure-mcp-connector",
      "computer-authority",
    ),
  );
}

async function ownedProcessFingerprint(application) {
  const electronProcesses = await application.evaluate(({ app }) =>
    app
      .getAppMetrics()
      .map((metric) => `${metric.type}:${metric.name ?? ""}:${metric.pid}`),
  );
  const runtimes = await runtimeProcessSnapshots(application);
  return [
    ...electronProcesses,
    ...runtimes.map((row) => `${row.kind}:${row.pid}:${row.processStart}`),
  ].sort();
}

const heldFalseFence = await launch("ordinary", {
  seedUnheldExecutionFence: true,
});
let unheldFenceFailure = null;
fenceUnheldSegment: try {
  if (!segmentSelected("fence-unheld")) break fenceUnheldSegment;
  const recovery = await readSummaryFenceRecovery(heldFalseFence.userData);
  assert.equal(recovery.status, "kept");
  assert.equal(recovery.code, "EXECUTION_FENCE_UNRECONCILED");
  assert.equal(recovery.held, false);

  const processesBeforeStart = await ownedProcessFingerprint(
    heldFalseFence.application,
  );
  const refusal = await heldFalseFence.window.evaluate(() =>
    window.farol.configure({ kind: "connector.start" }),
  );
  assert.equal(refusal.ok, false);
  assert.equal(refusal.error, "COMPUTER_FENCE_UNHELD");
  assert.equal(refusal.snapshot.status, "ready");
  assert.equal(
    refusal.snapshot.settings.connectors.secureMcp.runtime,
    null,
    "connector.start must never record a runtime when the fence refuses it",
  );
  assert.equal(
    refusal.snapshot.settings.connectors.secureMcp.credential,
    "missing",
    "connector.start must never touch the credential store when the fence refuses it",
  );

  const processesAfterStart = await ownedProcessFingerprint(
    heldFalseFence.application,
  );
  assert.deepEqual(
    processesAfterStart,
    processesBeforeStart,
    "a refused connector.start must not start or stop any owned process",
  );

  const launchRootEntries = await secureMcpLaunchRootEntries(
    heldFalseFence.userData,
  );
  assert.deepEqual(
    launchRootEntries.sort(),
    ["execution-fence"],
    "connector.start must not write a launch contract when the fence refuses it",
  );

  cases.push("connector-refuses-unheld-summary-fence");
} catch (error) {
  unheldFenceFailure = error;
  throw error;
} finally {
  try {
    await close(heldFalseFence, {
      // The fixture seeds a malformed execution fence even when a selected
      // lane skips its assertions. Teardown still expects the fail-closed
      // connector result and preserves any earlier assertion failure.
      expectedUnconfirmed: ["connector"],
    });
  } catch (cleanupError) {
    if (unheldFenceFailure) {
      throw new AggregateError(
        [unheldFenceFailure, cleanupError],
        `E2E_UNHELD_FENCE_AND_CLEANUP_FAILED:${String(unheldFenceFailure.message ?? unheldFenceFailure)}`,
      );
    }
    throw cleanupError;
  }
}

const reconciledFence = await launch();
fenceReconciledSegment: try {
  if (!segmentSelected("fence-reconciled")) break fenceReconciledSegment;
  // No fence record stands on a first launch, so nothing is reconciled and
  // nothing is recorded of it.
  await assert.rejects(readSummaryFenceRecovery(reconciledFence.userData), {
    code: "ENOENT",
  });

  const result = await reconciledFence.window.evaluate(() =>
    window.farol.configure({ kind: "connector.start" }),
  );
  // Nothing configures a tunnel client or credential in this fixture, so the
  // connector still fails to start; only the exact refusal code matters here.
  assert.equal(result.ok, false);
  assert.notEqual(result.error, "COMPUTER_FENCE_UNHELD");
  assert.equal(result.error, "CONNECTOR_CONFIGURE_FAILED");

  cases.push("connector-start-admitted-when-fence-reconciled");
} finally {
  await close(reconciledFence);
}

if (segmentSelected("legacy-start-order")) {
  // Startup, ordinary launch, both start orders and the healthy fence must drain.
  // The unheld fence requires an unconfirmed connector and cannot count.
  assert.ok(quitProofs >= 5, `E2E_QUIT_PROOF_INCOMPLETE:${quitProofs}`);
  cases.push("quit-terminates-exact-owned-processes");
}
const repeatedCaseIds = cases.filter(
  (caseId, index) => cases.indexOf(caseId) !== index,
);
assert.deepEqual(
  repeatedCaseIds,
  [],
  `E2E_CASE_IDS_NOT_UNIQUE:${[...new Set(repeatedCaseIds)].join(",")}`,
);

// The declared cases, not the ones this run happened to record, decide
// whether the run is complete: a case neither executed nor explicitly blocked
// makes the run FAIL whatever else passed.
// A selected run reproduces part of the lane on purpose, so the lane's
// required cases are not its contract.  It is reported as SELECTED, never
// PASS, which is what keeps it out of every binding and out of any claim
// that the lane's required cases were satisfied.
const missingRequiredCases = selectionActive
  ? []
  : missingCases(
      development ? "development-build" : "sealed-package",
      cases,
      blockedCases,
    );
if (missingRequiredCases.length > 0) {
  evidenceAttempt.recordFailure(
    "contract",
    `E2E_REQUIRED_CASE_MISSING:${missingRequiredCases.join(",")}`,
  );
}
const blockingObservations = blockingObservationsOf(harnessObservations);
const productAgentQualification =
  laneContract(evidenceLane).productAgentQualification;
const report = {
  schema: 1,
  status: selectionActive
    ? "SELECTED"
    : missingRequiredCases.length > 0 || blockingObservations.length > 0
      ? "FAIL"
      : blockedCases.length > 0
        ? "BLOCKED"
        : "PASS",
  selection,
  productAgentQualification,
  harnessObservations,
  lane: development ? "development-build" : "sealed-package",
  artifactSha256: artifact.artifactSha256,
  sourceCommit: artifact.sourceCommit,
  sourceTreeDigest: artifact.sourceTreeDigest,
  sourceDirty: artifact.sourceDirty,
  windowPolicy: { hiddenRunsOnly: true },
  caseCount: cases.length,
  uniqueCaseCount: new Set(cases).size,
  cases,
  blockedCases,
  skippedCases,
};
await fs.writeFile(
  path.join(evidenceRoot, "report.json"),
  `${JSON.stringify(report, null, 2)}\n`,
);
await evidenceAttempt.finish(report.status, {
  cases,
  productAgentQualification,
  blockedCases,
  skippedCases,
});
process.stdout.write(`${JSON.stringify(report, null, 2)}\n`);
if (missingRequiredCases.length > 0) {
  process.stderr.write(
    `E2E_REQUIRED_CASE_MISSING:${JSON.stringify(missingRequiredCases)}\n`,
  );
  process.exitCode = 1;
}
if (blockedCases.length > 0) {
  process.stderr.write(
    `E2E_REQUIRED_CASES_BLOCKED:${JSON.stringify(blockedCases)}\n`,
  );
  process.exitCode = 1;
}
// The informational kinds are still said out loud, on their own line, so a
// reader of the log sees them without the exit code claiming a failure.
const informationalObservations = harnessObservations.filter(
  (entry) => entry.severity === "informational",
);
if (informationalObservations.length > 0) {
  process.stderr.write(
    `E2E_HARNESS_OBSERVED:${JSON.stringify(informationalObservations)}\n`,
  );
}
if (blockingObservations.length > 0) {
  process.stderr.write(
    `E2E_CLOSED_BEFORE_INSPECTION:${JSON.stringify(blockingObservations)}\n`,
  );
  process.exitCode = 1;
}
