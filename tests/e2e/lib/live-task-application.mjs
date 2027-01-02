// The built application over one disposable profile, signed in at the loopback
// ChatGPT page, so that it admits live ChatGPT tasks. Its windows stay hidden.
// Setup is not walked through: the provider's page is the only thing a live
// task needs, and no connector, tunnel or workspace is claimed.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { once } from "node:events";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { _electron } from "playwright-core";
import { parseQuitReceipt } from "../../../apps/desktop/host/quit/record/receipt.ts";
import { treeDigest } from "../../../tooling/artifact-digest.mjs";
import { openEvidenceAttempt } from "../../../tooling/evidence-attempt.mjs";
import {
  EVIDENCE_LANES,
  missingCases,
} from "../../../tooling/evidence-cases.mjs";
import { desktopIdentity } from "../../../tooling/harness-identity.ts";
import { sourceIdentity } from "../../../tooling/source-identity.mjs";
import { displayEnvironment } from "../../support/electron.mjs";
import { testedApp } from "../../support/linux-app/layout.mjs";
import {
  startChatGptFixture,
  stopChatGptFixture,
} from "../fixtures/chatgpt-site.mjs";
import { createDisposableProfile } from "./disposable-profile.mjs";

const EXIT_MS = 30_000;

/** Asks until the answer is neither null nor false, and says what it waited for. */
export async function until(read, label, timeoutMs = 20_000) {
  const deadline = performance.now() + timeoutMs;
  for (;;) {
    const value = await read();
    if (value !== null && value !== false) return value;
    if (performance.now() > deadline) throw new Error(`E2E_TIMEOUT:${label}`);
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
}

/**
 * Runs one evidence lane: `journey` gets the profile and returns the report to
 * keep. The lane passes only with every case that is declared for it, or names
 * the ones it did not run in `report.notRun`.
 */
export async function runLiveTaskLane(lane, journey) {
  const root = process.cwd();
  const source = sourceIdentity(root);
  const { buildRoot, executable, manifest, identity } = await testedApp(
    root,
    source,
  );
  const artifact = {
    artifactSha256: await treeDigest(buildRoot),
    sourceCommit: manifest.sourceCommit,
    sourceTreeDigest: manifest.sourceTreeDigest,
    sourceDirty: manifest.dirty,
    buildId: identity.buildId,
    builtAt: identity.builtAt,
  };
  const attempt = await openEvidenceAttempt(
    path.join(root, EVIDENCE_LANES[lane].root),
    {
      lane,
      input: {
        runner: { pid: process.pid, ppid: process.ppid },
        platform: process.platform,
        ...artifact,
      },
    },
  );
  // Admission and cleanup must name the same physical directory.
  const temporary = await fs.realpath(os.tmpdir());
  const disposable = createDisposableProfile(temporary, attempt.directory);
  // First, so that the receipt of a cancelled run also lists what is copied.
  disposable.installProcessHandlers();
  attempt.installProcessHandlers();
  let profile;
  let report;
  let clean = false;
  const failed = (name, error) => {
    clean = false;
    // A later failure may follow from the first, which alone is recorded.
    console.error(error);
    attempt.recordFailure(name, error);
  };
  try {
    profile = await openProfile(
      { buildRoot, executable },
      temporary,
      disposable,
    );
    report = { schema: 1, ...artifact, ...(await journey(profile)) };
    clean = report.status === "PASS";
    const missing = missingCases(lane, report.cases, report.notRun);
    if (missing.length)
      failed("contract", `E2E_REQUIRED_CASE_MISSING:${missing.join(",")}`);
  } catch (error) {
    failed("journey", error);
  }
  if (!disposable.removeSync()) failed("cleanup", "E2E_PROFILE_KEPT");
  try {
    await profile?.stop();
  } catch (error) {
    failed("cleanup", error);
  }
  // A run that left a case out proves less than its lane, so it is no PASS.
  const status = !clean ? "FAIL" : report.notRun?.length ? "SELECTED" : "PASS";
  if (report) {
    report.status = status;
    await fs.writeFile(
      path.join(attempt.directory, "report.json"),
      `${JSON.stringify(report, null, 2)}\n`,
    );
  }
  const terminal = await attempt.finish(status, { cases: report?.cases ?? [] });
  if (terminal.status === "FAIL") process.exitCode = 1;
  return { status: terminal.status, report };
}

async function openProfile({ buildRoot, executable }, temporary, disposable) {
  const { home } = disposable;
  const appData = path.join(home, "app-data");
  await fs.mkdir(appData, { mode: 0o700 });
  const proof = randomUUID();
  await fs.writeFile(path.join(home, ".farol-e2e-root"), proof, {
    mode: 0o600,
  });
  const site = await startChatGptFixture();
  const desktop = desktopIdentity("dev", appData);
  const stateRoot = path.join(desktop.userData, "farol-state");
  disposable.record([
    path.join(stateRoot, "live-tasks", "live-tasks.json"),
    path.join(stateRoot, "last-quit.json"),
    path.join(stateRoot, "running.json"),
  ]);
  const env = {
    FAROL_E2E: "1",
    FAROL_E2E_APP_DATA: appData,
    FAROL_E2E_TEST_ROOT: home,
    FAROL_E2E_TEST_PROOF: proof,
    FAROL_E2E_CHATGPT_URL: site.url,
    FAROL_ENVIRONMENT: "dev",
    HOME: home,
    PATH: "/usr/bin:/bin:/usr/sbin:/sbin",
    LANG: "en_US.UTF-8",
    LC_ALL: "en_US.UTF-8",
    TMPDIR: temporary,
    ...displayEnvironment(),
  };
  let running = null;

  async function launch() {
    assert.equal(running, null, "E2E_ONE_APPLICATION_AT_A_TIME");
    const application = await disposable.start(() =>
      _electron.launch({
        executablePath: executable,
        args: [
          path.join(buildRoot, "main.cjs"),
          "--preview-window-mode=hidden",
        ],
        env,
        chromiumSandbox: true,
        timeout: 20_000,
      }),
    );
    const child = application.process();
    // A startup the application refuses says why on its own output only.
    child.stderr?.pipe(process.stderr, { end: false });
    const terminal = once(child, "exit");
    running = { application, child, terminal, window: null };
    const window = await application.firstWindow();
    running.window = window;
    await until(async () => {
      const state = await window.evaluate(() => window.farol?.bootstrap());
      return (
        state?.runtimeState === "ready" &&
        state.configuration.status === "ready"
      );
    }, "BOOTSTRAP_READY");
    return instance(running);
  }

  function instance(host) {
    const { application, window } = host;
    const surfaces = () =>
      application.evaluate(
        ({ webContents }, origin) =>
          webContents.getAllWebContents().flatMap((contents) => {
            if (contents.isDestroyed()) return [];
            const url = contents.getURL();
            if (!url.startsWith(`${origin}/`)) return [];
            return [
              {
                id: contents.id,
                url,
                taskId: new URL(url).searchParams.get("farol-e2e-task"),
                loading: contents.isLoading(),
              },
            ];
          }),
        new URL(site.url).origin,
      );
    // Runs a script in the page of one surface, by the contents' own id: a
    // page may change its address, and with it what names the task.
    const inSurface = (id, script) =>
      application.evaluate(
        ({ webContents }, input) => {
          const contents = webContents.fromId(input.id);
          if (!contents || contents.isDestroyed())
            throw new Error("E2E_SURFACE_GONE");
          return contents.executeJavaScript(input.script, true);
        },
        { id, script },
      );
    const surfaceOf = (taskId) =>
      until(
        async () => {
          const found = (await surfaces()).filter(
            (surface) => surface.taskId === taskId && !surface.loading,
          );
          assert.ok(found.length <= 1, "E2E_SURFACE_AMBIGUOUS");
          return found[0] ?? null;
        },
        `SURFACE:${taskId ?? "home"}`,
      );
    const windows = () =>
      application.evaluate(({ BrowserWindow }) =>
        BrowserWindow.getAllWindows().map((item) => ({
          visible: item.isVisible(),
          focused: item.isFocused(),
        })),
      );
    return Object.freeze({
      application,
      window,
      pid: host.child.pid,
      surfaces,
      surfaceOf,
      inSurface,
      windows,
      task: (command) =>
        window.evaluate((value) => window.farol.task(value), command),
      tasks: async (observe) => {
        if (!observe)
          return (await window.evaluate(() => window.farol.bootstrap())).tasks;
        const result = await window.evaluate(async () => {
          const { tasks, configuration } = await window.farol.bootstrap();
          if (configuration.status !== "ready")
            return { tasks, admission: { ready: false } };
          const setup = configuration.settings.setup.chatgpt;
          return {
            tasks,
            admission: {
              ready: true,
              reachable: setup.reachable === "reachable",
              configured: setup.configured === true,
              uncertain: setup.outcomeUnknown === true,
              verified: setup.verified !== null,
            },
          };
        });
        observe?.(result.admission);
        return result.tasks;
      },
      // The page's own control signs in; what admits a task is the
      // application's own observation of the page after it.
      async signIn() {
        const opened = await window.evaluate(() =>
          window.farol.configure({ kind: "chatgpt.open-browser" }),
        );
        assert.equal(opened.ok, true, JSON.stringify(opened));
        const { id } = await surfaceOf(null);
        await inSurface(
          id,
          `(() => {
            const login = document.querySelector('[data-testid="login-button"]');
            if (!login.hidden) login.click();
          })()`,
        );
        const checked = await window.evaluate(() =>
          window.farol.configure({ kind: "chatgpt.verify" }),
        );
        assert.equal(checked.ok, true, JSON.stringify(checked));
        assert.equal(checked.evidence?.state, "authenticated");
        return { ok: checked.ok === true, authenticated: true };
      },
    });
  }

  // Quits as the owner does and requires the exact process to end. The receipt
  // names what was not confirmed; only a confirmed Quit removes the run marker.
  async function quit(unconfirmed = []) {
    const host = running;
    const open = await instance(host).windows();
    assert.ok(open.length > 0, "E2E_WINDOW_MISSING");
    for (const item of open)
      assert.deepEqual(item, { visible: false, focused: false });
    const requestedAt = Date.now();
    // The answer may be lost with the process; the exit is the outcome.
    void host.application
      .evaluate(({ app }) => void setImmediate(() => app.quit()))
      .catch(() => undefined);
    let timer;
    const [code, signal] = await Promise.race([
      host.terminal,
      new Promise((_, reject) => {
        timer = setTimeout(
          () => reject(new Error("E2E_QUIT_UNCONFIRMED")),
          EXIT_MS,
        );
      }),
    ]).finally(() => clearTimeout(timer));
    running = null;
    assert.deepEqual({ code, signal }, { code: 0, signal: null });
    const parsed = parseQuitReceipt(
      await fs.readFile(path.join(stateRoot, "last-quit.json"), "utf8"),
    );
    assert.equal(parsed.ok, true, `E2E_QUIT_RECEIPT:${parsed.reason}`);
    assert.ok(Date.parse(parsed.receipt.at) >= requestedAt, "E2E_QUIT_STALE");
    assert.deepEqual(parsed.receipt.unconfirmed, unconfirmed);
    assert.equal(parsed.receipt.drained, unconfirmed.length === 0);
    const marker = path.join(stateRoot, "running.json");
    if (unconfirmed.length)
      assert.equal(
        JSON.parse(await fs.readFile(marker, "utf8")).pid,
        host.child.pid,
      );
    else await assert.rejects(fs.lstat(marker), { code: "ENOENT" });
  }

  return Object.freeze({
    stateRoot,
    chatGptPartition: desktop.chatGptPartition,
    launch,
    quit,
    /**
     * Marks Setup as finished once, in the settings of a profile that no
     * application runs on. It is a synthetic historical Finish: it shows the
     * ordinary Home and proves nothing of the steps.
     */
    async finishSetup() {
      assert.equal(running, null, "E2E_FINISH_SETUP_NEEDS_A_QUIT");
      const file = path.join(stateRoot, "config.json");
      const settings = JSON.parse(await fs.readFile(file, "utf8"));
      settings.setup.journey.dismissed = true;
      settings.general.openAtLaunch = "home";
      await fs.writeFile(file, `${JSON.stringify(settings)}\n`);
    },
    // After the application has ended: the server waits for its connections.
    stop: () => stopChatGptFixture(site),
  });
}
