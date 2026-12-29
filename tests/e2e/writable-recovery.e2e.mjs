import { confirmedGuide, folderGuide } from "./lib/folder-guide.ts";
import { desktopIdentity as harnessDesktopIdentity } from "../../tooling/harness-identity.ts";
/**
 * Explicit hidden macOS Dev lane. Build clean committed bytes first:
 * task dev -- --check
 * node tests/e2e/writable-recovery.e2e.mjs --run-native
 *   --source-sha <exact committed SHA> --build-id <qualified build ID>
 * Optional --scenario normal|crash (default both).
 * Never automatically rerun a scenario.
 * Synthetic loopback account/provider only. No installed/live-provider, OS sleep,
 * interrupted-effect or arbitrary-descendant qualification. Profiles are retained.
 */
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { once } from "node:events";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { _electron as electron } from "playwright-core";
import { sourceIdentity } from "../../tooling/source-identity.mjs";
import { qualifyGoBuild } from "./qualified-go-build.mjs";
import {
  ELECTRON_RUNTIME,
  assertRuntimeObservation,
  observeElectronRuntime,
} from "../../tooling/runtime-contract.mjs";
import {
  startChatGptFixture,
  stopChatGptFixture,
} from "./fixtures/chatgpt-site.mjs";
import { readCanary } from "./fixtures/go-read-discard-witness.mjs";
import {
  writableSettings,
  quitReceiptWitness,
} from "./lib/writable-profile.mjs";

import {
  freshChatNamespaces,
  selectFreshChatJournal,
  assertFreshReady,
  assertPreservedAcrossStart,
  assertPreservedEntries,
  custodyAfterStart,
  journalSaysNothing,
} from "./fixtures/fresh-startup-witness.ts";
import { createRequire } from "node:module";

const root = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "../..",
);
const buildRoot = path.join(root, "_output/build/app");
const hash = (bytes) => createHash("sha256").update(bytes).digest("hex");
const contract = {
  schema: "farol-writable-recovery-native/2",
  owned: "tests/e2e/writable-recovery.e2e.mjs",
  modes: [
    "--contract",
    "--run-native --source-sha SHA --build-id ID [--scenario normal|crash]",
  ],
  coverage: {
    nativeFileLifecycle:
      "Guarded File edit/read/result ACK across fresh generations",
    setupFinish:
      "Synthetic historical completion only; no current attachment or owner Finish proof",
    shell: "NOT_RUN: writable launch claims are not Shell execution evidence",
  },
  normal:
    "Normal Home/Go -> approved disposable folder -> Go-owned guarded File edit/read/result ACK -> confirmed Quit -> same-profile fresh Home/writable generation -> original disk custody -> second File edit/read/result ACK -> confirmed Quit",
  crash:
    "Normal Home/Go -> guarded File work -> exact observed Electron host SIGKILL -> observe original direct Go child absent -> one same-profile fresh Home/writable startup -> original journals/UNKNOWN unchanged in place and failed-run marker copied -> new File result/read/ACK -> confirmed Quit",
  limits: [
    "Synthetic loopback account/connection fixture and disposable workspace, no Chat Send or live-provider verification",
    "Historical Setup dismissed=true is disposable fixture input, not proof that Finish is admitted or persisted by the current UI",
    "Go owns Settings edit admission/pending/result; existing typed host storage performs conditional filesystem writes, not an autonomous model tool call",
    "Hidden windows; no focus, real picker, provider/control plane, installed profile, reboot, interrupted-effect or Shell qualification",
    "Exact observed direct child absence is not arbitrary descendant settlement or an original Go terminal/ACK receipt after host SIGKILL",
    "Historical Desktop prepared/readonly/null metadata is seeded only after the disposable original host/direct Go child are absent; it is not production or original historical state",
    "Original Chat disk custody is checked; no original saved-answer UI read or legacy-operation replay is performed",
    "Ambiguous or refused startup fails this scenario; no automatic recovery or retry",
  ],
};
const lifecycle = ["normal", "crash"];

export function lifecycleStatus(requested, rows) {
  if (
    !requested.length ||
    requested.length !== rows.length ||
    !rows.every(
      ({ name, status }, index) =>
        lifecycle.includes(name) &&
        requested[index] === name &&
        status === "PASS",
    )
  )
    return "FAILED_OR_BLOCKED";
  if (requested.length === 1) return "SELECTED";
  return new Set(requested).size === lifecycle.length &&
    requested.length === lifecycle.length
    ? "PASS_FILE_LIFECYCLE"
    : "FAILED_OR_BLOCKED";
}

function noProviderSends(ledger) {
  assert.equal(ledger.attemptedSends, 0, "WRITABLE_ATTEMPTED_SEND");
  assert.equal(ledger.acceptedSends, 0, "WRITABLE_ACCEPTED_SEND");
  assert.deepEqual(ledger.ledger, []);
  assert.deepEqual(ledger.turns, []);
}

export async function finishProvider(site, row) {
  try {
    await bounded(stopChatGptFixture(site), "FIXTURE_CLOSE_UNKNOWN", 5000);
    row.terminalLedger = site.driver.snapshot();
    noProviderSends(row.terminalLedger);
  } catch (error) {
    row.status = "FAILED_OR_UNKNOWN";
    row.terminalLedger ??= site.driver.snapshot();
    throw error;
  }
}

if (import.meta.main) {
  const args = process.argv.slice(2);
  if (args.length === 0 || (args.length === 1 && args[0] === "--contract")) {
    process.stdout.write(JSON.stringify(contract, null, 2) + "\n");
  } else {
    assert.equal(args.shift(), "--run-native", "EXPLICIT_NATIVE_MODE_REQUIRED");
    const pins = {};
    while (args.length) {
      const key = args.shift(),
        value = args.shift();
      assert.ok(
        ["--source-sha", "--build-id", "--scenario"].includes(key) &&
          value &&
          !Object.hasOwn(pins, key),
        "INVALID_ARGUMENT",
      );
      pins[key] = value;
    }
    assert.match(pins["--source-sha"] ?? "", /^[a-f0-9]{40}$/u);
    assert.match(pins["--build-id"] ?? "", /^[a-f0-9]{64}$/u);
    assert.ok([undefined, "normal", "crash"].includes(pins["--scenario"]));
    await main(pins);
  }
}

async function bounded(promise, code, ms = 20000) {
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
function pause() {
  return new Promise((resolve) => setTimeout(resolve, 100));
}
async function regular(file) {
  const fd = await fs.open(
    file,
    fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK,
  );
  try {
    const before = await fd.stat({ bigint: true });
    assert.ok(
      before.isFile() &&
        before.nlink === 1n &&
        before.size <= 8n * 1024n * 1024n,
      "UNSAFE_WITNESS",
    );
    const bytes = await fd.readFile();
    const after = await fd.stat({ bigint: true });
    for (const key of [
      "dev",
      "ino",
      "mode",
      "uid",
      "gid",
      "nlink",
      "size",
      "mtimeNs",
      "ctimeNs",
    ])
      assert.equal(after[key], before[key], "WITNESS_CHANGED_DURING_READ");
    return {
      bytes,
      physical: Object.fromEntries(
        [
          "dev",
          "ino",
          "mode",
          "uid",
          "gid",
          "nlink",
          "size",
          "mtimeNs",
          "ctimeNs",
        ].map((key) => [key, String(before[key])]),
      ),
      sha256: hash(bytes),
    };
  } finally {
    await fd.close();
  }
}
async function json(file) {
  return JSON.parse((await regular(file)).bytes.toString("utf8"));
}
async function directory(file) {
  assert.equal(await fs.realpath(file), file, "DIRECTORY_REDIRECTED");
  const stat = await fs.lstat(file, { bigint: true });
  assert.ok(
    stat.isDirectory() &&
      stat.uid === BigInt(process.getuid()) &&
      (stat.mode & 0o777n) === 0o700n,
    "DIRECTORY_NOT_PRIVATE",
  );
  return {
    path: file,
    device: String(stat.dev),
    inode: String(stat.ino),
    uid: String(stat.uid),
  };
}
// Query only the exact observed owned parent or its already captured child
// PIDs. Never collect a machine-wide command/process inventory.
function processes(pids) {
  assert.ok(
    Array.isArray(pids) &&
      pids.length > 0 &&
      pids.length <= 64 &&
      pids.every((pid) => Number.isSafeInteger(pid) && pid > 1),
    "OWNED_PROCESS_QUERY_INVALID",
  );
  const result = spawnSync(
    "/bin/ps",
    ["-ww", "-p", pids.join(","), "-o", "pid=,ppid=,command="],
    { encoding: "utf8", maxBuffer: 256 * 1024, timeout: 3000 },
  );
  assert.equal(result.error, undefined, "OWNED_PROCESS_QUERY_UNKNOWN");
  assert.ok(
    result.status === 0 || (result.status === 1 && result.stdout.trim() === ""),
    "OWNED_PROCESS_QUERY_REFUSED",
  );
  return result.stdout.split("\n").flatMap((line) => {
    const match = /^\s*(\d+)\s+(\d+)\s+(.*)$/u.exec(line);
    if (!match) return [];
    const row = {
      pid: Number(match[1]),
      ppid: Number(match[2]),
      command: match[3],
    };
    assert.ok(pids.includes(row.pid), "PROCESS_QUERY_ESCAPED_OWNED_PIDS");
    return [row];
  });
}
function children(parent) {
  assert.ok(Number.isSafeInteger(parent) && parent > 1, "OWNED_PARENT_INVALID");
  const result = spawnSync("/usr/bin/pgrep", ["-P", String(parent)], {
    encoding: "utf8",
    maxBuffer: 4096,
    timeout: 3000,
  });
  assert.equal(result.error, undefined, "OWNED_CHILD_LOOKUP_UNKNOWN");
  if (result.status === 1 && result.stdout.trim() === "") return [];
  assert.equal(result.status, 0, "OWNED_CHILD_LOOKUP_REFUSED");
  const pids = result.stdout
    .trim()
    .split(/\s+/u)
    .map((value) => {
      assert.match(value, /^[1-9]\d*$/u);
      return Number(value);
    });
  return processes(pids).filter((row) => row.ppid === parent);
}
async function absent(observed) {
  const deadline = performance.now() + 15000;
  do {
    const remaining = observed.filter(({ pid }) => {
      try {
        process.kill(pid, 0);
        return true;
      } catch (error) {
        if (error.code === "ESRCH") return false;
        throw error;
      }
    });
    if (!remaining.length) return;
    await pause();
  } while (performance.now() < deadline);
  throw new Error("ORIGINAL_OBSERVED_CHILD_EXIT_UNKNOWN_NO_RELAUNCH");
}
// expected contents from a post-transition filesystem or manufacture records.
async function custody(stateRoot, workspace) {
  const result = {};
  async function walk(file, label) {
    const stat = await fs.lstat(file, { bigint: true });
    assert.equal(stat.isSymbolicLink(), false, "CUSTODY_SYMLINK");
    if (stat.isDirectory()) {
      result[label] = await directory(file);
      for (const name of (await fs.readdir(file)).sort())
        await walk(path.join(file, name), `${label}/${name}`);
    } else {
      const { bytes, sha256, physical } = await regular(file);
      result[label] = { sha256, physical };
      const [, session] =
        /^chat\/([^/]+)\/chat\/chat-lifecycle\.json$/u.exec(label) ?? [];
      if (session)
        result[label].saysNothing = journalSaysNothing(session, bytes);
    }
  }
  for (const name of ["profile.json", "chat", "computer/mutations"])
    await walk(path.join(stateRoot, "go-core", name), name);
  await walk(workspace, "workspace");
  return result;
}
function preserved(original, current, advancingJournal) {
  assertPreservedEntries(original, current, advancingJournal);
}

async function main(pins) {
  assert.equal(process.platform, "darwin");
  assert.equal(process.arch, "arm64");
  const source = sourceIdentity(root);
  assert.equal(source.commit, pins["--source-sha"], "SOURCE_PIN_MISMATCH");
  const build = await qualifyGoBuild(buildRoot, source);
  assert.equal(
    build.identity.buildId,
    pins["--build-id"],
    "BUILD_PIN_MISMATCH",
  );
  assertRuntimeObservation(
    await observeElectronRuntime(path.join(root, "node_modules/electron")),
    ELECTRON_RUNTIME,
  );
  const temp = await fs.realpath(os.tmpdir());
  assert.match(temp, /^\/private\/var\/folders\/[^/]+\/[^/]+\/T$/u);
  const retainedRoot = await fs.realpath(
    await fs.mkdtemp(path.join(temp, "farol-dev-onboarding-writable-")),
  );
  await fs.chmod(retainedRoot, 0o700);
  const evidence = path.join(
    root,
    "_output/evidence",
    `writable-recovery-${randomUUID()}.json`,
  );
  await fs.mkdir(path.dirname(evidence), { recursive: true, mode: 0o700 });
  const report = {
    contract,
    source,
    build: {
      identity: build.identity,
      core: build.manifest.core,
      manifestSha256: build.manifestSha256,
    },
    retainedRoot,
    evidence,
    startedAt: new Date().toISOString(),
    status: "running",
    requestedScenarios: pins["--scenario"] ? [pins["--scenario"]] : lifecycle,
    scenarios: [],
  };
  const save = () =>
    fs.writeFile(evidence, JSON.stringify(report, null, 2) + "\n", {
      mode: 0o600,
    });
  let cancelled = false;
  const cancel = () => {
    cancelled = true;
  };
  process.on("SIGINT", cancel);
  process.on("SIGTERM", cancel);
  const active = () => {
    assert.equal(cancelled, false, "CANCELLED_NO_RETRY");
  };
  await save();
  try {
    for (const name of report.requestedScenarios) {
      active();
      const row = {
        name,
        status: "running",
        launches: [],
        commands: [],
        writes: [],
      };
      report.scenarios.push(row);
      await save();
      try {
        await scenario({
          name,
          row,
          retainedRoot,
          temp,
          source,
          build,
          save,
          active,
        });
      } catch (error) {
        row.status = "FAILED_OR_UNKNOWN";
        row.error = String(error?.stack ?? error);
        await save();
      }
      // Independent fresh scenarios are not retries. An unknown owned lifetime
      // prevents spending the next launch, even with a different profile.
      if (
        row.launches.some(
          (launch) => !launch.terminal || !launch.originalGoChildAbsent,
        )
      )
        break;
    }
    assert.deepEqual(sourceIdentity(root), source, "SOURCE_CHANGED_DURING_RUN");
    await qualifyGoBuild(buildRoot, source);
    active();
    report.status = lifecycleStatus(
      report.requestedScenarios,
      report.scenarios,
    );
  } catch (error) {
    report.status = "FAILED_OR_UNKNOWN";
    report.error = String(error?.stack ?? error);
  } finally {
    report.finishedAt = new Date().toISOString();
    await save();
    process.removeListener("SIGINT", cancel);
    process.removeListener("SIGTERM", cancel);
    process.stdout.write(
      `${report.status}: ${evidence}\nretained: ${retainedRoot}\n`,
    );
    process.exitCode = ["PASS_FILE_LIFECYCLE", "SELECTED"].includes(
      report.status,
    )
      ? 0
      : 1;
  }
}

async function scenario({
  name,
  row,
  retainedRoot,
  temp,
  source,
  build,
  save,
  active,
}) {
  const profile = await fs.realpath(
    await fs.mkdtemp(path.join(temp, "farol-dev-onboarding-startup-")),
  );
  await fs.chmod(profile, 0o700);
  await fs.writeFile(
    path.join(retainedRoot, `${name}-profile.json`),
    JSON.stringify({ profile }) + "\n",
    { mode: 0o600, flag: "wx" },
  );
  const home = path.join(profile, "home"),
    appData = path.join(profile, "app-data"),
    workspace = path.join(profile, "workspace");
  const stateRoot = path.join(
    harnessDesktopIdentity("dev", appData).userData,
    "farol-state",
  );
  for (const dir of [home, stateRoot, workspace])
    await fs.mkdir(dir, { recursive: true, mode: 0o700 });
  await fs.writeFile(
    path.join(workspace, readCanary.relativePath),
    readCanary.text,
    { mode: 0o600, flag: "wx" },
  );
  await fs.writeFile(
    path.join(stateRoot, "config.json"),
    JSON.stringify(writableSettings(randomUUID())) + "\n",
    { mode: 0o600, flag: "wx" },
  );
  const proof = randomUUID();
  await fs.writeFile(path.join(profile, ".farol-e2e-root"), proof, {
    mode: 0o600,
    flag: "wx",
  });
  row.profile = profile;
  const session = {
    user: { id: "startup-synthetic-user" },
    account: { id: "startup-synthetic-account" },
    expires: new Date(Date.now() + 3600000).toISOString(),
  };

  let site, app, child, ended, launch, page;
  let logWrites = Promise.resolve();
  const hidden = async () => {
    const state = await bounded(
      app.evaluate(({ BrowserWindow, webContents }) => ({
        windows: BrowserWindow.getAllWindows().map((win) => ({
          visible: win.isVisible(),
          focused: win.isFocused(),
        })),
        urls: webContents
          .getAllWebContents()
          .map((contents) => contents.getURL()),
      })),
      "HIDDEN_STATE_UNKNOWN",
      5000,
    );
    assert.ok(
      state.windows.length > 0 &&
        state.windows.every((win) => !win.visible && !win.focused),
      "VISIBLE_OR_FOCUSED_WINDOW",
    );
    for (const url of state.urls)
      assert.ok(
        url === "" ||
          url === "about:blank" ||
          url.startsWith("file://") ||
          url.startsWith(site.origin + "/"),
        "EXTERNAL_BROWSER_ROUTE",
      );
    launch.windows = state;
    await save();
  };
  const configure = async (command) => {
    active();
    await hidden();
    const observation = { command, status: "issued" };
    row.commands.push(observation);
    await save();
    const reply = await bounded(
      page.evaluate((value) => window.farol.configure(value), command),
      "CONFIGURATION_OUTCOME_UNKNOWN_NO_RETRY",
    );
    observation.reply = reply;
    observation.status = "returned";
    await save();
    assert.equal(
      reply.ok,
      true,
      `CONFIGURATION_REFUSED:${command.kind}:${reply.error}`,
    );
    return reply;
  };
  const journal = () => json(launch.currentJournal);

  const start = async () => {
    active();
    assert.deepEqual(sourceIdentity(root), source);
    await qualifyGoBuild(buildRoot, source);
    launch = {
      ordinal: row.launches.length + 1,
      status: "launch-attempted",
      closeRequested: false,
    };
    row.launches.push(launch);
    await save();
    launch.namespacesBefore = await freshChatNamespaces(stateRoot);
    app = child = ended = page = undefined;
    app = await electron.launch({
      executablePath: createRequire(import.meta.url)("electron"),
      args: [path.join(buildRoot, "main.cjs"), "--preview-window-mode=hidden"],
      timeout: 15000,
      env: {
        HOME: home,
        TMPDIR: temp,
        PATH: "/usr/bin:/bin:/usr/sbin:/sbin",
        LANG: "en_US.UTF-8",
        LC_ALL: "en_US.UTF-8",
        FAROL_ENVIRONMENT: "dev",
        FAROL_E2E: "1",
        FAROL_E2E_APP_DATA: appData,
        FAROL_E2E_TEST_ROOT: profile,
        FAROL_E2E_TEST_PROOF: proof,
        FAROL_E2E_CHATGPT_URL: site.url,

        FAROL_E2E_WORKSPACE_ROOT: workspace,
        FAROL_E2E_WORKSPACE_FILE: path.join(workspace, readCanary.relativePath),
      },
    });
    child = app.process();
    launch.pid = child.pid;
    const original = launch;
    ended = once(child, "exit");
    ended.catch(() => undefined);
    child.once("exit", (code, signal) => {
      original.terminal = { code, signal };
    });
    for (const stream of ["stdout", "stderr"])
      child[stream].on("data", (chunk) => {
        // Only the disposable synthetic profile can contribute to these logs.
        logWrites = logWrites
          .then(() =>
            fs.appendFile(
              path.join(profile, `launch-${original.ordinal}.${stream}.log`),
              chunk,
              { mode: 0o600 },
            ),
          )
          .catch((error) => {
            original.logError = String(error);
          });
      });
    page = await app.firstWindow({ timeout: 15000 });
    page.setDefaultTimeout(15000);
    // Capture the original Go child before checking the shell so cleanup has its exact identity.
    const childBy = performance.now() + 15000;
    for (;;) {
      launch.children = children(child.pid);
      const observed = launch.children.filter((p) =>
        p.command.startsWith(path.join(buildRoot, "farol-backend") + " serve "),
      );
      assert.ok(observed.length <= 1, "AMBIGUOUS_CURRENT_GO_CHILD");
      if (observed.length === 1) {
        launch.backend = observed[0];
        break;
      }
      assert.ok(performance.now() < childBy, "CURRENT_GO_CHILD_NOT_OBSERVED");
      await pause();
    }
    await save();

    // Await native IPC in the host, under one original readiness deadline.
    // A page predicate is not the owner of an asynchronous bootstrap read.
    const readyBy = performance.now() + 20000;
    await page.locator(".desktop").waitFor({
      state: "visible",
      timeout: Math.max(1, readyBy - performance.now()),
    });
    let bootstrap;
    for (;;) {
      active();
      const remaining = readyBy - performance.now();
      assert.ok(remaining > 0, "NORMAL_BOOTSTRAP_DEADLINE");
      bootstrap = await bounded(
        page.evaluate(() => window.farol.bootstrap()),
        "BOOTSTRAP_READ_UNKNOWN_NO_RETRY",
        Math.min(3000, remaining),
      );
      assert.ok(performance.now() < readyBy, "NORMAL_BOOTSTRAP_DEADLINE");
      if (
        bootstrap.runtimeState === "ready" &&
        bootstrap.configuration.status === "ready"
      )
        break;
      await pause();
    }
    assert.equal(bootstrap.environment, "dev");
    assert.equal(
      bootstrap.applicationId,
      harnessDesktopIdentity("dev", "/").applicationId,
    );
    launch.startupSelection = {
      completed: bootstrap.configuration.settings.setup.journey.dismissed,
      openAtLaunch: bootstrap.configuration.settings.general.openAtLaunch,
    };
    await save();
    assert.equal(
      launch.startupSelection.completed,
      true,
      "FIXTURE_SETUP_COMPLETION_LOST",
    );
    assert.equal(
      launch.startupSelection.openAtLaunch,
      "home",
      "FIXTURE_STARTUP_DESTINATION_CROSSED",
    );
    launch.marker = await json(path.join(stateRoot, "running.json"));
    assert.equal(launch.marker.pid, child.pid);
    const current = await selectFreshChatJournal(
      stateRoot,
      launch.namespacesBefore,
    );
    launch.currentJournal = current.file;
    launch.currentJournalLabel = current.label;
    launch.journal = current.value;
    launch.generation = current.generation;
    assert.ok(launch.generation);
    await hidden();
    assert.equal(
      await app.evaluate(({ app }) => app.getPath("userData")),
      harnessDesktopIdentity("dev", appData).userData,
    );
    launch.children = children(child.pid);
    const backends = launch.children.filter((p) =>
      p.command.startsWith(path.join(buildRoot, "farol-backend") + " serve "),
    );
    assert.equal(backends.length, 1, "EXACT_GO_CHILD_NOT_OBSERVED");
    launch.backend = backends[0];
    assert.equal(
      /--startup-mode recovery/u.test(launch.backend.command),
      false,
      "WRONG_BACKEND_MODE",
    );
    assertFreshReady(
      await page.evaluate(() => window.farol.bootstrap()),
      launch.backend.command,
    );
    await page.getByRole("heading", { name: "Home", exact: true }).waitFor();
    launch.status = "normal-ready";
    await save();
  };
  const quit = async () => {
    assert.equal(launch.closeRequested, false, "DUPLICATE_QUIT_FORBIDDEN");
    await hidden();
    launch.closeRequested = true;
    launch.status = "quit-issued";
    await save();
    assert.equal(child.kill("SIGINT"), true, "QUIT_SIGNAL_NOT_DELIVERED");
    await bounded(ended, "QUIT_TERMINAL_UNKNOWN_NO_RETRY", 15000);
    await save();
    assert.deepEqual(launch.terminal, { code: 0, signal: null });
    await absent([launch.backend]);
    launch.originalGoChildAbsent = true;
    launch.quitReceipt = await json(path.join(stateRoot, "last-quit.json"));
    const cleanup = {
      exitObserved: true,
      exitCode: 0,
      signal: null,
      closeRequested: true,
    };
    launch.quitClassification = quitReceiptWitness(
      launch.quitReceipt,
      launch.marker,
      cleanup,
    );
    assert.equal(
      launch.quitClassification,
      "confirmed-clean-quit",
      "QUIT_DRAIN_UNCONFIRMED_NO_REOPEN",
    );
    await assert.rejects(fs.lstat(path.join(stateRoot, "running.json")), {
      code: "ENOENT",
    });
    launch.retiredJournal = await journal();
    assert.ok(launch.retiredJournal.retirement, "GO_RETIREMENT_MISSING");
    launch.status = "confirmed-quit";
    await save();
  };
  const edit = async (oldText, newText) => {
    const original = (
      await regular(path.join(workspace, readCanary.relativePath))
    ).bytes;
    const prepared = (
      await configure({
        kind: "computer.prepare-workspace-edit",
        workspaceId: row.workspaceId,
      })
    ).evidence;
    assert.equal(
      prepared.beforeSha256,
      hash(original),
      "GO_READ_HASH_MISMATCH",
    );
    const observation = {
      prepared,
      beforeSha256: hash(original),
      status: "apply-not-issued",
    };
    row.writes.push(observation);
    await save();
    observation.status = "apply-issued";
    await save();
    const applied = await configure({
      kind: "computer.apply-workspace-edit",
      operationId: prepared.operationId,
      oldText,
      newText,
    });
    const pending = applied.snapshot.settings.computer.pendingEdit;
    assert.equal(pending.backend, "go-owner-v2");
    assert.equal(pending.operationId, prepared.operationId);
    const expected = Buffer.from(
      original.toString("utf8").replace(oldText, newText),
    );
    assert.notDeepEqual(expected, original);
    const changed = await regular(
      path.join(workspace, readCanary.relativePath),
    );
    assert.deepEqual(changed.bytes, expected);
    const records = path.join(stateRoot, "go-core/computer/mutations");
    const names = (await fs.readdir(records)).sort();
    assert.equal(names.length, row.writes.length, "UNEXPECTED_GO_EFFECT_COUNT");
    observation.journals = [];
    for (const file of names)
      observation.journals.push({
        file,
        value: await json(path.join(records, file)),
      });
    assert.ok(
      observation.journals.some(
        ({ value }) =>
          value.record?.identity?.operationId === pending.operationId,
      ),
      "GO_MUTATION_ID_NOT_RETAINED",
    );
    const retained = observation.journals.find(
      ({ value }) => value.record.identity.operationId === pending.operationId,
    ).value;
    assert.equal(retained.schemaVersion, 2);
    assert.equal(retained.kind, "workspace_owner_mutation");
    assert.equal(retained.record.phase, "completed");
    assert.equal(
      retained.record.computerGeneration,
      pending.computerGeneration,
    );
    assert.equal(retained.record.outcome.receipt.beforeSha256, hash(original));
    assert.equal(retained.record.outcome.receipt.afterSha256, changed.sha256);
    observation.pending = pending;
    observation.result = await configure({
      kind: "computer.observe-workspace-edit",
      operationId: pending.operationId,
    });
    assert.equal(observation.result.evidence.resultRetention, "durable");
    assert.equal(observation.result.evidence.afterSha256, changed.sha256);
    const acknowledged = await configure({
      kind: "computer.ack-workspace-edit",
      operationId: pending.operationId,
    });
    assert.equal(acknowledged.snapshot.settings.computer.pendingEdit, null);
    // Fresh app-owned Go snapshot after the effect; never acknowledge or replay
    // an unknown effect. Cancel only this new read/preview, without Apply.
    const read = await configure({
      kind: "computer.prepare-workspace-edit",
      workspaceId: row.workspaceId,
    });
    assert.equal(read.evidence.beforeSha256, changed.sha256);
    await configure({
      kind: "computer.cancel-workspace-edit",
      operationId: read.evidence.operationId,
    });
    observation.read = read.evidence;
    observation.afterSha256 = changed.sha256;
    observation.status = "confirmed-applied-read-acknowledged";
    await save();
  };
  try {
    site = await startChatGptFixture({
      controlledScenario: {
        account: session,
        conversationId: "writable-no-send",
        selection: {
          model: "controlled-model",
          effort: "low",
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
      },
    });
    await start();
    const added = await configure({ kind: "computer.add-workspace" });
    const workspaceSettings = added.snapshot.settings.computer.workspaces[0];
    row.workspaceId = workspaceSettings.workspaceId;
    const guide = folderGuide(
      added.snapshot.settings,
      build.identity.buildId,
      row.workspaceId,
    );
    const checked = confirmedGuide(guide, await configure(guide));
    const folderCheck = checked.computer.workspaces[0].accessCheck;
    assert.equal(folderCheck?.buildId, guide.buildId);
    assert.equal(folderCheck?.computerGeneration, checked.computer.generation);
    assert.deepEqual(
      folderCheck?.rootIdentity,
      checked.computer.workspaces[0].rootIdentity,
    );
    await configure({ kind: "chatgpt.open-browser" });
    const readiness = await configure({ kind: "chatgpt.verify" });
    assert.equal(readiness.evidence.state, "authenticated");
    const write = folderGuide(
      readiness.snapshot.settings,
      build.identity.buildId,
      row.workspaceId,
      { access: "write" },
    );
    const writable = confirmedGuide(write, await configure(write));
    assert.equal(writable.computer.workspaces[0].access, "write");
    await edit(
      "Farol disposable read canary",
      "Farol disposable first edited canary",
    );
    await assert.rejects(
      fs.lstat(
        path.join(
          stateRoot,
          "chatgpt-task-journal",
          "chatgpt-task-journal.json",
        ),
      ),
      { code: "ENOENT" },
    );
    row.legacyGoMirror = "PASS-no-active-legacy-journal-after-native-File-ACK";
    row.beforeTransition = await custody(stateRoot, workspace);
    row.ledger = site.driver.snapshot();
    await save();
    noProviderSends(row.ledger);
    if (name === "normal") {
      await quit();
      row.afterQuit = await custody(stateRoot, workspace);
      preserved(
        row.beforeTransition,
        row.afterQuit,
        row.launches[0].currentJournalLabel,
      );
      await start();
      assert.notEqual(
        launch.generation,
        row.launches[0].generation,
        "GENERATION_REUSED",
      );
      row.afterReopen = await custody(stateRoot, workspace);
      assertPreservedAcrossStart(row.afterQuit, row.afterReopen);
      await edit(
        "Farol disposable first edited canary",
        "Farol disposable second edited canary",
      );
      row.writable = "PASS-two-normal-generations";
      await quit();
    } else {
      const marker = await regular(path.join(stateRoot, "running.json"));
      assert.deepEqual(
        processes([launch.backend.pid]).find(
          (p) => p.pid === launch.backend.pid,
        ),
        launch.backend,
        "ORIGINAL_GO_CHILD_CHANGED",
      );
      launch.closeRequested = true;
      launch.status = "SIGKILL-issued";
      await save();
      assert.equal(
        child.kill("SIGKILL"),
        true,
        "EXACT_HOST_SIGKILL_NOT_DELIVERED",
      );
      await bounded(ended, "ORIGINAL_HOST_TERMINAL_UNKNOWN", 15000);
      await save();
      assert.deepEqual(launch.terminal, { code: null, signal: "SIGKILL" });
      await absent(launch.children);
      launch.originalGoChildAbsent = true;
      launch.goTerminalReceipt =
        "NOT_AVAILABLE-host-killed; observed-exact-original-child-absence-only";
      assert.deepEqual(
        await regular(path.join(stateRoot, "running.json")),
        marker,
      );
      row.afterCrash = await custody(stateRoot, workspace);
      preserved(row.beforeTransition, row.afterCrash);
      // A distinct NEW retained profile: seed only the historical Desktop
      // duplicate that older builds produced. This fixture is explicit; the
      // original quarantined c52 profile is never reopened, fixed or replayed.
      const operationId = randomUUID();
      const legacyRoot = path.join(stateRoot, "chatgpt-task-journal");
      const legacyFile = path.join(legacyRoot, "chatgpt-task-journal.json");
      await assert.rejects(fs.lstat(legacyFile), { code: "ENOENT" });
      await fs.mkdir(legacyRoot, { mode: 0o700, recursive: true });
      const timestamp = new Date().toISOString();
      const legacyBytes = Buffer.from(
        JSON.stringify({
          schema: 1,
          operationId,
          kind: "readonly",
          phase: "prepared",
          createdAt: timestamp,
          updatedAt: timestamp,
          result: null,
        }) + "\n",
      );
      await fs.writeFile(legacyFile, legacyBytes, { flag: "wx", mode: 0o600 });
      const legacyOriginal = await regular(legacyFile);
      row.historicalLegacyFixture = {
        operationId,
        sha256: legacyOriginal.sha256,
        physical: legacyOriginal.physical,
        limit:
          "Explicit old-format metadata fixture on a NEW disposable profile; File/Go operations and startup are actual; Chat/history UI is NOT RUN. No production/historical profile was edited.",
      };
      await save();
      await start();
      row.normalAPI = await page.evaluate(() => ({
        normal: typeof window.farol,
        recovery: typeof window.farolRecovery,
      }));
      assert.deepEqual(row.normalAPI, {
        normal: "object",
        recovery: "undefined",
      });
      assert.notEqual(
        launch.generation,
        row.launches[0].generation,
        "OLD_GENERATION_REUSED",
      );
      const coreRoot = path.join(stateRoot, "go-core");
      assert.deepEqual(
        (await fs.readdir(coreRoot)).filter((name) =>
          /^chat-retired-/u.test(name),
        ),
        [],
        "FRESH_START_RENAMED_ORIGINAL_CHAT",
      );
      assert.deepEqual(
        await regular(legacyFile),
        legacyOriginal,
        "LEGACY_UNKNOWN_CHANGED_OR_CONSUMED",
      );
      const copies = [];
      for (const name of await fs.readdir(
        path.join(stateRoot, "run-history"),
      )) {
        const file = path.join(stateRoot, "run-history", name, "running.json");
        const copy = await regular(file);
        if (copy.sha256 === marker.sha256) copies.push(copy);
      }
      assert.equal(copies.length, 1, "ORIGINAL_FAILED_RUN_COPY_NOT_UNIQUE");
      assert.deepEqual(copies[0].bytes, marker.bytes);
      assert.equal(
        (await json(path.join(stateRoot, "running.json"))).pid,
        child.pid,
      );
      row.afterRecovery = await custody(stateRoot, workspace);
      assertPreservedAcrossStart(row.beforeTransition, row.afterRecovery);
      assert.deepEqual(
        site.driver.snapshot(),
        row.ledger,
        "FRESH_START_PROVIDER_ACTIVITY",
      );
      row.preservation =
        "PASS-original-Chat-and-UNKNOWN-in-place; failed-run-bytes-copied";
      await save();
      await edit(
        "Farol disposable first edited canary",
        "Farol disposable second edited canary",
      );
      row.writable = "PASS-fresh-writable-generation-after-exact-host-crash";
      assert.deepEqual(
        await regular(legacyFile),
        legacyOriginal,
        "LEGACY_UNKNOWN_CHANGED_AFTER_NEW_WRITE",
      );
      assert.deepEqual(
        site.driver.snapshot(),
        row.ledger,
        "NEW_WRITE_SENT_PROVIDER_MESSAGE",
      );
      await quit();
      row.afterRecoveryQuit = await custody(stateRoot, workspace);
      for (const [key, value] of Object.entries(
        custodyAfterStart(row.beforeTransition).kept,
      ))
        if (key === "chat" || key.startsWith("chat/"))
          assert.deepEqual(
            row.afterRecoveryQuit[key],
            value,
            `ORIGINAL_CHAT_CHANGED:${key}`,
          );
    }
  } finally {
    // One ordinary cleanup attempt only if neither Quit nor fault was issued.
    // No replacement process, marker repair, profile deletion or automatic retry.
    if (app && launch && !launch.closeRequested && !launch.terminal) {
      launch.closeRequested = true;
      launch.status = "failure-cleanup-quit-issued";
      try {
        await save();
        await bounded(
          app.evaluate(({ app }) => void setImmediate(() => app.quit())),
          "CLEANUP_QUIT_CALL_UNKNOWN",
          5000,
        );
        await bounded(ended, "CLEANUP_TERMINAL_UNKNOWN", 15000);
        assert.ok(launch.backend, "CLEANUP_ORIGINAL_GO_CHILD_NOT_OBSERVED");
        await absent([launch.backend]);
        launch.originalGoChildAbsent = true;
      } catch (error) {
        launch.cleanupError = String(error);
      }
    }
    try {
      if (site) await finishProvider(site, row);
    } finally {
      await logWrites;
      await save();
    }
  }
  row.status = "PASS";
}
