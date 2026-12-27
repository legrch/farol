// Opens and closes live ChatGPT tasks in batches, restarts the application
// between two of them and holds what is left to fixed bounds. The built
// application and its Go core run hidden over one disposable profile; the
// provider is the loopback ChatGPT page, so its latency proves nothing of the
// real one.
//
//   node tests/e2e/lifecycle-soak.e2e.mjs [--cycles=50] [--seed=260917] [--idle-ms=0]
//
// The seed moves the restarts and the order of the overlays, so that a declared
// series can show the bounds hold across interleavings. `--idle-ms` adds one
// pause at a seeded batch.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs/promises";
import os from "node:os";
import { parseArgs } from "node:util";
import { retentionDiagnostics } from "../../tooling/soak-retention.mjs";
import { notRunLine } from "../support/electron.mjs";
import { runLiveTaskLane, until } from "./lib/live-task-application.mjs";
import { runtimeProcessSnapshots } from "./runtime-process.mjs";

const { values } = parseArgs({
  options: {
    cycles: { type: "string", default: "50" },
    seed: { type: "string", default: "260917" },
    "idle-ms": { type: "string", default: "0" },
  },
});
function integer(name, minimum, maximum) {
  const value = Number(values[name]);
  assert.ok(
    /^\d+$/u.test(values[name]) && value >= minimum && value <= maximum,
    `E2E_INVALID_OPTION:${name}`,
  );
  return value;
}

const lifecycleSoakBudget = Object.freeze({
  seed: integer("seed", 0, 2 ** 31 - 1),
  warmupCycles: 5,
  measuredCycles: integer("cycles", 20, 1_000),
  batchSize: 5,
  createTotalP95Ms: 2_500,
  createLocalEstimateP95Ms: 1_000,
  closeP95Ms: 750,
  overlayP95Ms: 500,
  finalWorkingSetDeltaKiB: 128 * 1_024,
  workingSetSlopeKiBPerBatch: 8 * 1_024,
  finalFdDelta: 32,
  finalProcessDelta: 2,
  finalActiveResourceDelta: 10,
});
const { seed, batchSize } = lifecycleSoakBudget;
const idleMs = integer("idle-ms", 0, 120_000);
const batches = lifecycleSoakBudget.measuredCycles / batchSize;
assert.ok(Number.isInteger(batches), "E2E_INVALID_OPTION:cycles");
// One restart in each half of the run. Fifty cycles at the default seed restart
// after batches 3 and 8.
const half = Math.floor(batches / 2);
const recoveryBatches = [
  1 + ((1 + (seed % 4)) % half),
  half + 1 + ((Math.floor(seed / 8) % 4) % (half - 1)),
];
const idleBatch =
  idleMs > 0 ? 1 + (Math.floor(seed / 32) % Math.min(batches, 10)) : null;
const overlayOf = (batch) =>
  (seed + batch) % 2 === 0 ? "quick-switcher" : "task-menu";

function percentile(measured, quantile) {
  assert.ok(measured.length > 0);
  const sorted = [...measured].sort((left, right) => left - right);
  return sorted[
    Math.min(sorted.length - 1, Math.ceil(quantile * sorted.length) - 1)
  ];
}

function linearSlope(measured) {
  const meanX = (measured.length - 1) / 2;
  const meanY =
    measured.reduce((sum, value) => sum + value, 0) / measured.length;
  let numerator = 0;
  let denominator = 0;
  measured.forEach((value, index) => {
    numerator += (index - meanX) * (value - meanY);
    denominator += (index - meanX) ** 2;
  });
  return numerator / denominator;
}

async function fileDescriptorCount(pid) {
  if (process.platform === "linux")
    return (await fs.readdir(`/proc/${pid}/fd`)).length;
  const listed = spawnSync(
    "/usr/sbin/lsof",
    ["-n", "-P", "-a", "-p", String(pid), "-Ff"],
    { encoding: "utf8" },
  );
  assert.equal(listed.status, 0, `E2E_SOAK_LSOF_FAILED:${listed.stderr}`);
  return listed.stdout
    .split("\n")
    .filter((line) => /^f(?:cwd|err|mem|rtd|txt|[0-9]+)$/u.test(line)).length;
}

const taskSurfaces = async (app) =>
  (await app.surfaces()).filter(({ taskId }) => taskId !== null);
const downloadGuards = (app, partition) =>
  app.application.evaluate(
    ({ session }, name) =>
      session.fromPartition(name).listenerCount("will-download"),
    partition,
  );

async function measure(app, partition) {
  const main = await app.application.evaluate(({ app, webContents }) => {
    const processMetrics = app.getAppMetrics().map((metric) => ({
      pid: metric.pid,
      type: metric.type,
      name: metric.name,
      workingSetSizeKiB: metric.memory?.workingSetSize ?? 0,
      privateBytesKiB: metric.memory?.privateBytes ?? 0,
    }));
    const activeResourceTypes = {};
    const active = process.getActiveResourcesInfo();
    for (const resource of active)
      activeResourceTypes[resource] = (activeResourceTypes[resource] ?? 0) + 1;
    return {
      webContentsCount: webContents
        .getAllWebContents()
        .filter((contents) => !contents.isDestroyed()).length,
      processMetrics,
      processCount: processMetrics.length,
      workingSetSizeKiB: processMetrics.reduce(
        (total, metric) => total + metric.workingSetSizeKiB,
        0,
      ),
      activeResourceCount: active.length,
      activeResourceTypes,
    };
  });
  const windows = await app.windows();
  return {
    ...main,
    windowCount: windows.length,
    visibleWindowCount: windows.filter(({ visible }) => visible).length,
    taskSurfaceCount: (await taskSurfaces(app)).length,
    downloadListenerCount: await downloadGuards(app, partition),
    runtimePids: (await runtimeProcessSnapshots(app.application)).map(
      ({ pid }) => pid,
    ),
    fileDescriptorCount: await fileDescriptorCount(app.pid),
  };
}

function assertBounded(metrics, baseline) {
  const within = (name, delta) =>
    assert.ok(
      metrics[name] <= baseline[name] + delta,
      `E2E_SOAK_BOUND:${name}:${baseline[name]}+${delta}<${metrics[name]}`,
    );
  assert.equal(metrics.windowCount, 1);
  assert.equal(metrics.visibleWindowCount, 0);
  assert.equal(metrics.taskSurfaceCount, 0);
  assert.equal(metrics.webContentsCount, baseline.webContentsCount);
  assert.ok(metrics.downloadListenerCount <= 1);
  assert.deepEqual(metrics.runtimePids, [], "E2E_SOAK_RUNTIME_CHILD");
  within("processCount", lifecycleSoakBudget.finalProcessDelta);
  within("fileDescriptorCount", lifecycleSoakBudget.finalFdDelta);
  within("workingSetSizeKiB", lifecycleSoakBudget.finalWorkingSetDeltaKiB);
  within("activeResourceCount", lifecycleSoakBudget.finalActiveResourceDelta);
}

// Opens one overlay over the tasks and closes it from the keyboard. The time
// covers both, not the way to the page that has the button.
async function overlay(app, kind, label) {
  const { window } = app;
  const search = window.getByRole("dialog", { name: "Find a page" });
  const openSearch = () =>
    window.getByRole("button", { name: "Find a page", exact: true }).click();
  let dialog = search;
  let open = openSearch;
  if (kind === "task-menu") {
    await openSearch();
    await search.getByRole("button", { name: label, exact: true }).click();
    await search.waitFor({ state: "hidden" });
    const button = window.getByRole("button", {
      name: "Chat options",
      exact: true,
    });
    await button.waitFor();
    dialog = window.getByRole("dialog", { name: "Chat options" });
    open = () => button.click();
  }
  const startedAt = performance.now();
  await open();
  await dialog.waitFor({ state: "visible" });
  await window.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
  return performance.now() - startedAt;
}

async function batch(
  app,
  partition,
  timings,
  overlayKind,
  number,
  observations,
) {
  const created = [];
  for (let index = 0; index < batchSize; index += 1) {
    const startedAt = performance.now();
    const answer = await app.task({ kind: "task.create-chatgpt" });
    const totalMs = performance.now() - startedAt;
    if (answer.ok !== true) {
      // Observe the disposable fixture without initiating another verification.
      const admission = await app.window
        .evaluate(async () => {
          const { configuration } = await window.farol.bootstrap();
          if (configuration.status !== "ready") return { ready: false };
          const setup = configuration.settings.setup.chatgpt;
          return {
            ready: true,
            reachable: setup.reachable === "reachable",
            configured: setup.configured === true,
            uncertain: setup.outcomeUnknown === true,
            verified: setup.verified !== null,
          };
        })
        .catch(() => null);
      assert.fail(
        JSON.stringify({
          batch: number,
          index,
          error: answer.error,
          observations,
          admission,
        }),
      );
    }
    const surface = await app.surfaceOf(answer.selectedTaskId);
    created.push(answer.selectedTaskId);
    const providerMs = await app.inSurface(
      surface.id,
      "performance.getEntriesByType('navigation')[0]?.duration ?? 0",
    );
    timings?.createTotalMs.push(totalMs);
    timings?.providerNavigationMs.push(providerMs);
    timings?.createLocalEstimateMs.push(Math.max(0, totalMs - providerMs));
  }
  const tasks = await app.tasks();
  assert.deepEqual(
    tasks.map(({ taskId }) => taskId).sort(),
    [...created].sort(),
  );
  assert.equal((await taskSurfaces(app)).length, batchSize);
  assert.equal(
    await downloadGuards(app, partition),
    1,
    "E2E_SOAK_LIVE_DOWNLOAD_GUARD",
  );
  if (overlayKind)
    timings.overlayMs.push(await overlay(app, overlayKind, tasks[0].label));
  for (const taskId of created.reverse()) {
    const startedAt = performance.now();
    const closed = await app.task({ kind: "task.close", taskId });
    timings?.closeMs.push(performance.now() - startedAt);
    assert.equal(closed.ok, true, JSON.stringify(closed));
  }
  await until(
    async () => (await taskSurfaces(app)).length === 0,
    "SOAK_TASK_SURFACES_CLOSED",
  );
  assert.deepEqual(await app.tasks(), []);
}

const { status, report } = await runLiveTaskLane(
  "lifecycle-soak",
  async (profile) => {
    const partition = profile.chatGptPartition;
    let observations;
    const start = async () => {
      const launched = await profile.launch();
      observations = { verify: await launched.signIn() };
      return launched;
    };
    const load = () => ({
      loadAverage: os.loadavg(),
      freeMemoryBytes: os.freemem(),
    });
    const loadBefore = load();
    const startedAt = performance.now();
    const samples = [];
    const recoveryEvents = [];
    const timings = {
      createTotalMs: [],
      providerNavigationMs: [],
      createLocalEstimateMs: [],
      closeMs: [],
      overlayMs: [],
    };

    let app = await start();
    await batch(app, partition, null, null, 0, observations);
    const baseline = await measure(app, partition);
    assert.equal(baseline.downloadListenerCount, 1);
    assertBounded(baseline, baseline);
    for (let number = 1; number <= batches; number += 1) {
      await batch(
        app,
        partition,
        timings,
        overlayOf(number),
        number,
        observations,
      );
      if (recoveryBatches.includes(number)) {
        await profile.quit();
        app = await start();
        assert.deepEqual(
          await app.tasks((admission) => {
            observations.bootstrap = admission;
          }),
          [],
        );
        recoveryEvents.push({ batch: number, kind: "application-restart" });
      }
      if (number === idleBatch) {
        await new Promise((resolve) => setTimeout(resolve, idleMs));
        recoveryEvents.push({ batch: number, kind: "idle-pause", ms: idleMs });
      }
      const metrics = await measure(app, partition);
      assertBounded(metrics, baseline);
      samples.push({ batch: number, cycles: number * batchSize, ...metrics });
    }

    const latency = Object.fromEntries(
      Object.entries(timings).map(([name, measured]) => [
        name,
        { p50: percentile(measured, 0.5), p95: percentile(measured, 0.95) },
      ]),
    );
    const workingSetSlopeKiBPerBatch = linearSlope(
      samples.map((sample) => sample.workingSetSizeKiB),
    );
    // Every budget is judged, and the raw measurements are written even when
    // one is exceeded: a failed run stays evidence instead of disappearing.
    const budgetVerdicts = {
      createTotalP95Ms: {
        measured: latency.createTotalMs.p95,
        budget: lifecycleSoakBudget.createTotalP95Ms,
      },
      createLocalEstimateP95Ms: {
        measured: latency.createLocalEstimateMs.p95,
        budget: lifecycleSoakBudget.createLocalEstimateP95Ms,
      },
      closeP95Ms: {
        measured: latency.closeMs.p95,
        budget: lifecycleSoakBudget.closeP95Ms,
      },
      overlayP95Ms: {
        measured: latency.overlayMs.p95,
        budget: lifecycleSoakBudget.overlayP95Ms,
      },
      workingSetSlopeKiBPerBatch: {
        measured: workingSetSlopeKiBPerBatch,
        budget: lifecycleSoakBudget.workingSetSlopeKiBPerBatch,
      },
    };
    const budgetFailures = Object.entries(budgetVerdicts)
      .filter(([, verdict]) => !(verdict.measured <= verdict.budget))
      .map(([name]) => name);

    await profile.quit();
    app = await start();
    assert.deepEqual(await app.tasks(), []);
    const afterRestart = await measure(app, partition);
    assertBounded(afterRestart, baseline);
    await profile.quit();

    const complete = lifecycleSoakBudget.measuredCycles >= 50;
    return {
      status: budgetFailures.length === 0 ? "PASS" : "FAIL",
      evidence: "FIXTURE_APP",
      durationMs: performance.now() - startedAt,
      workload: {
        seed,
        warmupCycles: lifecycleSoakBudget.warmupCycles,
        measuredCycles: lifecycleSoakBudget.measuredCycles,
        batchSize,
        recoveryBatches,
        idlePause: idleBatch && { batch: idleBatch, ms: idleMs },
        overlaySequence: Array.from({ length: batches }, (_, index) =>
          overlayOf(index + 1),
        ),
        provider: "deterministic local ChatGPT fixture",
      },
      budgets: lifecycleSoakBudget,
      budgetVerdicts,
      budgetFailures,
      latency,
      resources: {
        baseline,
        samples,
        afterRestart,
        recoveryEvents,
        workingSetSlopeKiBPerBatch,
      },
      // Another reading of the same samples, judged by nothing, that does not
      // span the two restarts inside the measured window.
      retentionDiagnostics: retentionDiagnostics({
        baseline,
        samples,
        recoveryEvents,
      }),
      cases: [
        "fifty-task-create-close-cycles",
        "five-concurrent-task-surfaces",
        "alternating-task-menu-and-quick-switcher-overlays",
        "two-same-state-application-recoveries",
        "zero-provider-surfaces-after-each-batch",
        "single-shared-download-guard",
        "no-runtime-child",
        "bounded-process-fd-resource-and-memory-trend",
        "zero-task-restart",
      ].slice(complete ? 0 : 1),
      notRun: complete
        ? []
        : [
            {
              name: "fifty-task-create-close-cycles",
              reason: `this run measures ${lifecycleSoakBudget.measuredCycles} cycles`,
            },
          ],
      host: {
        platform: process.platform,
        arch: process.arch,
        release: os.release(),
        logicalCpuCount: os.cpus().length,
        totalMemoryBytes: os.totalmem(),
        load: { before: loadBefore, after: load() },
      },
    };
  },
);
if (report) {
  const { seed: _, ...budgets } = report.budgets;
  // A passing Linux lane keeps only such lines, and the numbers are the point.
  process.stdout.write(
    `LINUX_ELECTRON_SOAK ${JSON.stringify({
      durationMs: Math.round(report.durationMs),
      cycles: report.workload.measuredCycles,
      recoveryBatches,
      budgetFailures: report.budgetFailures,
      latency: report.latency,
      workingSetSlopeKiBPerBatch: report.resources.workingSetSlopeKiBPerBatch,
      samples: [
        report.resources.baseline,
        ...report.resources.samples,
        report.resources.afterRestart,
      ].map((sample) => [
        sample.workingSetSizeKiB,
        sample.processCount,
        sample.fileDescriptorCount,
        sample.activeResourceCount,
      ]),
      budgets,
    })}\n`,
  );
  process.stdout.write(notRunLine(report.notRun));
}
process.stdout.write(`Live task lifecycle soak: ${status}\n`);
