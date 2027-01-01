// Built React/Electron/Go with disposable fixtures. No real account or tunnel.
import { devImage, qualifyDevImage } from "../support/dev-image.mjs";
import assert from "node:assert/strict";
import { parseOwnerLaunchResult } from "../../tooling/owner-launch-result.mjs";
import { automaticHomeWitness } from "./lib/dev-dual-launch-witness.mjs";
import { constants } from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { randomUUID, createHash } from "node:crypto";
import { once } from "node:events";
import { spawn } from "node:child_process";
import { _electron } from "playwright-core";
import { Client } from "@modelcontextprotocol/client";
import { StdioClientTransport } from "@modelcontextprotocol/client/stdio";
import { sourceIdentity } from "../../tooling/source-identity.mjs";
import {
  desktopIdentity,
  productName,
} from "../../tooling/harness-identity.ts";
import {
  assertRuntimeObservation,
  observeElectronRuntime,
} from "../../tooling/runtime-contract.mjs";
import { qualifyGoBuild } from "./qualified-go-build.mjs";
import {
  waitForReactShell,
  openSetup,
  setupStep,
  connectMac,
  disconnectMac,
  readSetupSettings,
} from "./current-react-setup.mjs";
import {
  startChatGptFixture,
  stopChatGptFixture,
} from "./fixtures/chatgpt-site.mjs";
import {
  beginQuitObservation,
  readQuitObservation,
  assertFreshQuit,
} from "./lib/native-quit-observation.mjs";
import {
  assertNativePreviewAdmission,
  refreshNativePreviewIsolation,
  recheckNativePreviewIsolation,
} from "./native-preview-admission.mjs";
import { configuredMcp } from "./lib/configured-mcp.mjs";

const repeatAfterFinish = process.argv[2] === "--repeat-after-finish";
const rebuildReopen = process.argv[2] === "--finish-rebuild-reopen";
const finishReopen = rebuildReopen || process.argv[2] === "--finish-reopen";
assert.deepEqual(
  process.argv.slice(2),
  repeatAfterFinish
    ? ["--repeat-after-finish"]
    : finishReopen
      ? [rebuildReopen ? "--finish-rebuild-reopen" : "--finish-reopen"]
      : [],
  "SETUP_JOURNEY_ARGUMENTS_INVALID",
);
const root = process.cwd();
const source = sourceIdentity(root);
const { buildRoot, executable: executablePath } = devImage(root);
let build = await qualifyGoBuild(buildRoot, source);
let image = await qualifyDevImage(root, build.identity.buildId);
const runtimeRoot = await fs.realpath(
  process.env.FAROL_RENDERER_TEST_ELECTRON_ROOT ??
    path.join(root, "node_modules/electron"),
);
const runtime = await observeElectronRuntime(runtimeRoot);
assertRuntimeObservation(runtime);
async function runScenario(scenario) {
  const expectedFinalSends = repeatAfterFinish ? 2 : 1;
  const trackQuits = finishReopen || repeatAfterFinish;
  const appName = `${productName} Setup Fixture`;
  const id = randomUUID();
  const output = path.join(root, "_output/evidence/setup-journey", id);
  await fs.mkdir(output, { recursive: true, mode: 0o700 });
  const home = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-e2e-home-")),
  );
  await fs.chmod(home, 0o700);
  const proof = randomUUID();
  await fs.writeFile(path.join(home, ".farol-e2e-root"), proof, {
    mode: 0o600,
  });
  const auxiliary = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-guided-setup-")),
  );
  await fs.chmod(auxiliary, 0o700);
  await fs.writeFile(path.join(auxiliary, ".farol-e2e-root"), proof, {
    mode: 0o600,
  });
  const appData = path.join(home, "app-data");
  const workspace = path.join(auxiliary, "workspace");
  await fs.mkdir(appData, { mode: 0o700 });
  await fs.mkdir(workspace, { mode: 0o700 });
  const tunnel = path.join(auxiliary, "tunnel-client.cjs");
  await fs.writeFile(
    tunnel,
    `#!${process.execPath}\n${await fs.readFile(new URL("./tunnel-client.fixture.cjs", import.meta.url), "utf8")}`,
    { mode: 0o700 },
  );
  const report = {
    schema: 1,
    id,
    scenario,
    status: "running",
    source,
    buildId: build.identity.buildId,
    runtime,
    image,
    home,
    mode: "hidden",
    liveProvider: "NOT RUN",
    installed: "NOT RUN",
    postFinishHome: finishReopen ? [] : undefined,
    nativeQuits: trackQuits ? [] : undefined,
    steps: {
      signin: "NOT RUN",
      folders: "NOT RUN",
      connection: "NOT RUN",
      attachment: "NOT RUN",
    },
    negativeCases: scenario === "happy" ? "covered by matrix" : scenario,
    cleanup: "pending",
    limits: [
      "Synthetic external provider/tunnel; actual local Go MCP call and production UI callbacks",
      "No real OAuth, MFA, live app, installed product or generic descendant proof",
    ],
  };
  const save = () =>
    fs.writeFile(
      path.join(output, "report.json"),
      JSON.stringify(report, null, 2) + "\n",
      { mode: 0o600 },
    );
  await save();
  let application,
    page,
    fixture,
    terminal,
    closed,
    userData,
    admission,
    quitAttempted = false;
  let sendCount = 0;
  // Presses that a draft in the composer held back.
  let heldPresses = 0;
  const peers = [];
  const hash = (x) => createHash("sha256").update(x).digest("hex");
  async function bounded(promise, label, ms = 15000) {
    let timer;
    try {
      return await Promise.race([
        promise,
        new Promise((_, reject) => {
          timer = setTimeout(() => reject(Error(label)), ms);
        }),
      ]);
    } finally {
      clearTimeout(timer);
    }
  }
  async function poll(read, accept, label, ms = 15000) {
    const deadline = Date.now() + ms;
    for (;;) {
      const value = await read();
      if (accept(value)) return value;
      assert.ok(Date.now() < deadline, label);
      await new Promise((r) => setTimeout(r, 50));
    }
  }
  // The fixture's ChatGPT answers the Ping with one status call over the
  // connector socket; that call is what completes the step.
  async function verify(prompt) {
    sendCount++;
    assert.ok(sendCount <= expectedFinalSends, "SETUP_SEND_REPLAYED");
    assert.equal(prompt, "farol test");
    if (scenario === "late-call") return;
    await callFarol();
  }
  async function callFarol() {
    const connectorRoot = path.join(
      userData,
      "farol-state/secure-mcp-connector",
    );
    const args = JSON.parse(
      await fs.readFile(
        path.join(connectorRoot, "state/farol-e2e-tunnel-init.json"),
        "utf8",
      ),
    );
    assert.ok(Array.isArray(args) && args.every((v) => typeof v === "string"));
    assert.equal(args.filter((v) => v === "--mcp-command").length, 1);
    const match =
      /'--launch-contract' '(\/private\/tmp\/farol-mcp-[A-Za-z0-9-]+\/computer-go-launch\.json)'$/u.exec(
        args[args.indexOf("--mcp-command") + 1],
      );
    assert.ok(match, "SETUP_GO_LAUNCH_UNRECOGNIZED");
    const launchFile = await fs.realpath(match[1]);
    assert.equal(launchFile, match[1]);
    const launch = JSON.parse(await fs.readFile(launchFile, "utf8"));
    assert.equal(launch.schema, "farol-go-connector/1");
    assert.equal(
      launch.lifecycleRoot,
      await fs.realpath(path.join(connectorRoot, "computer-authority")),
    );
    assert.equal(
      launch.opened.endpoint.binding.buildId,
      build.identity.buildId,
    );
    const mcp = await configuredMcp(
      args[args.indexOf("--mcp-command") + 1],
      path.join(buildRoot, "farol-backend"),
    );
    const transport = new StdioClientTransport({
      command: mcp.command,
      args: mcp.args,
      cwd: root,
      env: {
        HOME: home,
        PATH: "/usr/bin:/bin:/usr/sbin:/sbin",
        TMPDIR: os.tmpdir(),
      },
      stderr: "pipe",
    });
    const client = new Client({
      name: "setup-journey-fixture",
      version: "1.0.0",
    });
    const peer = { client, transport, closeAttempted: false };
    peers.push(peer);
    const start = transport.start.bind(transport);
    transport.start = async () => {
      const pending = start();
      peer.child = transport._process;
      assert.ok(peer.child && peer.child.pid === transport.pid);
      peer.terminal = once(peer.child, "exit");
      await pending;
    };
    try {
      await bounded(client.connect(transport), "SETUP_MCP_CONNECT_TIMEOUT");
      const result = await bounded(
        client.callTool({
          name: "computer_connection_status",
          arguments: {},
        }),
        "SETUP_MCP_CALL_TIMEOUT",
      );
      assert.equal(result.isError ?? false, false);
      assert.equal(result.structuredContent?.status, "ok");
    } finally {
      await closePeer(peer);
    }
  }
  async function closePeer(peer) {
    if (peer.closeAttempted) return;
    peer.closeAttempted = true;
    await bounded(peer.client.close(), "SETUP_MCP_CLOSE_TIMEOUT");
    if (peer.child) {
      if (peer.child.exitCode === null && peer.child.signalCode === null)
        await bounded(peer.terminal, "SETUP_MCP_TERMINAL_TIMEOUT");
      assert.equal(peer.child.exitCode, 0);
      assert.equal(peer.child.signalCode, null);
    }
  }
  async function settledPing() {
    const directory = path.join(userData, "farol-state/operations");
    const entries = [];
    for (const name of (await fs.readdir(directory))
      .sort()
      .filter((n) => /^[0-9]{13}-[a-f0-9-]{36}\.jsonl$/u.test(n))) {
      const file = path.join(directory, name);
      const info = await fs.lstat(file);
      assert.ok(
        info.isFile() && !info.isSymbolicLink() && info.size <= 128 * 1024,
        "SETUP_OPERATION_SEGMENT_INVALID",
      );
      for (const line of (await fs.readFile(file, "utf8")).trim().split("\n")) {
        if (!line) continue;
        const entry = JSON.parse(line);
        if (entry.kind === "connector.test-connection") entries.push(entry);
      }
    }
    const starts = entries.filter((e) => e.lifecycle?.phase === "started");
    assert.ok(
      starts.length <= expectedFinalSends + heldPresses,
      "SETUP_PING_REPLAYED",
    );
    if (starts.length === 0) return null;
    const latest = starts.at(-1);
    const done = entries.filter(
      (e) =>
        e.lifecycle?.id === latest.lifecycle.id &&
        e.lifecycle.phase === "observed",
    );
    assert.ok(done.length <= 1, "SETUP_PING_SETTLEMENT_AMBIGUOUS");
    return done[0] ?? null;
  }

  async function quit() {
    assert.equal(quitAttempted, false);
    admission = await refreshNativePreviewIsolation(admission, application);
    quitAttempted = true;
    const stateRoot = path.join(userData, "farol-state");
    const before = await readQuitObservation(stateRoot);
    const request = beginQuitObservation(before, report.pid);
    const original = application;
    const dispatch = trackQuits
      ? application
          .evaluate(({ app }) => {
            app.quit();
          })
          .then(
            () => "returned",
            () => "transport-ended-or-rejected",
          )
      : application.close();
    if (!trackQuits) await bounded(dispatch, "SETUP_QUIT_TIMEOUT");
    const [code, signal] = await bounded(
      terminal,
      "SETUP_TERMINAL_TIMEOUT",
      60000,
    );
    await bounded(closed, "SETUP_CLOSE_TIMEOUT");
    report.terminal = { pid: report.pid, code, signal };
    assert.equal(code, 0);
    assert.equal(signal, null);
    report.quit = assertFreshQuit(
      request,
      await readQuitObservation(stateRoot),
      report.terminal,
    );
    await assert.rejects(fs.lstat(path.join(stateRoot, "running.json")), {
      code: "ENOENT",
    });
    if (trackQuits) {
      await bounded(dispatch, "SETUP_QUIT_DISPATCH_TIMEOUT");
      await bounded(original.close(), "SETUP_QUIT_DRIVER_CLOSE_TIMEOUT");
    }
    application = null;
    report.cleanup = "confirmed";
    if (trackQuits)
      report.nativeQuits.push({
        pid: report.pid,
        terminal: report.terminal,
        quit: report.quit,
        markerRemoved: true,
      });
    await save();
  }
  try {
    fixture = await startChatGptFixture({
      setupVerification: {
        appName: scenario === "wrong-app" ? "Other Setup App" : appName,
        verify,
        readinessDelayMs: finishReopen || repeatAfterFinish ? 1500 : 0,
      },
    });
    const launchOptions = {
      executablePath,
      args: [path.join(buildRoot, "main.cjs"), "--preview-window-mode=hidden"],
      env: {
        FAROL_E2E: "1",
        FAROL_E2E_APP_DATA: appData,
        FAROL_E2E_TEST_ROOT: home,
        FAROL_E2E_TEST_PROOF: proof,
        FAROL_E2E_CHATGPT_URL: fixture.url,
        FAROL_E2E_WORKSPACE_ROOT: workspace,
        FAROL_E2E_TUNNEL_CLIENT: tunnel,
        FAROL_ENVIRONMENT: "dev",
        HOME: home,
        PATH: "/usr/bin:/bin:/usr/sbin:/sbin",
        LANG: "en_US.UTF-8",
        TMPDIR: os.tmpdir(),
      },
      timeout: 20000,
    };
    userData = desktopIdentity("dev", appData).userData;
    await fs.mkdir(userData, { mode: 0o700 });
    admission = await assertNativePreviewAdmission(
      path.join(root, "_output/unused-owner-preview-state"),
      {
        profileRoot: home,
        proof,
        launchOptions,
        fixture: fixture.server,
        auxiliaryRoot: auxiliary,
      },
    );
    application = await _electron.launch(launchOptions);
    report.pid = application.process().pid;
    terminal = once(application.process(), "exit");
    closed = once(application.process(), "close");
    page = await application.firstWindow();
    // The first window can precede the final atomic startup diagnostics. Wait
    // for those writes before taking the one-shot isolation witness; never
    // waive a disappearing path or retry a consumed admission receipt.
    for (const [name, expected] of [
      [".farol-startup-stage", "startup-complete"],
      [".farol-connector-resume-stage", "connector-resume-skipped"],
    ]) {
      await poll(
        async () => {
          let handle;
          try {
            handle = await fs.open(
              path.join(home, name),
              constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK,
            );
            const info = await handle.stat();
            // Atomic replacement can unlink this already-open descriptor.
            // It is not positive evidence: wait for the current named file.
            if (info.nlink === 0) return "";
            assert.ok(
              info.isFile() &&
                info.nlink === 1 &&
                info.uid === process.getuid() &&
                (info.mode & 0o777) === 0o600 &&
                info.size <= 256,
              "SETUP_STARTUP_STAGE_UNSAFE",
            );
            const buffer = Buffer.alloc(257);
            const { bytesRead } = await handle.read(
              buffer,
              0,
              buffer.length,
              0,
            );
            assert.ok(bytesRead <= 256, "SETUP_STARTUP_STAGE_UNSAFE");
            if ((await handle.stat()).nlink === 0) return "";
            return buffer.subarray(0, bytesRead).toString("utf8").trim();
          } catch (error) {
            if (error.code === "ENOENT") return "";
            throw error;
          } finally {
            await handle?.close();
          }
        },
        (value) => value === expected,
        "SETUP_STARTUP_NOT_SETTLED",
      );
    }
    report.startupDiagnosticsSettled = true;
    const paths = await application.evaluate(({ app, BrowserWindow }) => ({
      pid: process.pid,
      home: app.getPath("home"),
      userData: app.getPath("userData"),
      sessionData: app.getPath("sessionData"),
      temp: app.getPath("temp"),
      windows: BrowserWindow.getAllWindows().map((w) => ({
        visible: w.isVisible(),
        focused: w.isFocused(),
      })),
    }));
    admission = await recheckNativePreviewIsolation(
      admission,
      paths,
      application.process(),
    );
    userData = paths.userData;
    assert.equal(userData, desktopIdentity("dev", appData).userData);
    assert.equal(paths.sessionData, userData);
    assert.ok(paths.windows.every((w) => !w.visible && !w.focused));
    await waitForReactShell(page);
    let settings = await readSetupSettings(page);
    assert.equal(settings.computer.workspaces.length, 0);
    assert.equal(settings.connectors.secureMcp.credential, "missing");
    assert.equal(settings.setup.journey.dismissed, false);
    report.currentStep = "signin";
    await openSetup(page);
    await setupStep(page, "signin");
    await page
      .getByRole("button", { name: /^(Sign in|Open ChatGPT)$/ })
      .click();
    await page.locator(".sign-in-context").waitFor();
    const browserId = await poll(
      () =>
        application.evaluate(
          ({ webContents }, url) =>
            webContents
              .getAllWebContents()
              .filter((w) => !w.isDestroyed() && w.getURL() === url)
              .map((w) => w.id),
          fixture.url,
        ),
      (v) => v.length === 1,
      "SETUP_BROWSER_UNCONFIRMED",
    );
    await application.evaluate(
      ({ webContents }, id) =>
        webContents
          .fromId(id)
          .executeJavaScript(
            `document.querySelector('[data-testid="login-button"]').click()`,
          ),
      browserId[0],
    );
    await page
      .getByRole("button", { name: "Back to setup", exact: true })
      .click();
    await poll(
      () => readSetupSettings(page),
      (v) => v.setup.chatgpt.reachable === "reachable",
      "SETUP_SIGNIN_NOT_CONFIRMED",
    );
    const selectedModelLabel = await application.evaluate(
      ({ webContents }, id) =>
        webContents
          .fromId(id)
          .executeJavaScript(
            `document.querySelector('[aria-label="Select ChatGPT model"]').innerText`,
          ),
      browserId[0],
    );
    assert.equal(selectedModelLabel, "Thinking effort\n6 Instant");
    report.fixtureModelLabel = selectedModelLabel;
    report.steps.signin = "PASS";
    await save();
    report.currentStep = "folders";
    await page.getByRole("button", { name: "Continue", exact: true }).click();
    await page
      .getByRole("button", { name: "+ Add workspace", exact: true })
      .click();
    await page.getByText("✓ Works", { exact: true }).waitFor();
    settings = await readSetupSettings(page);
    assert.equal(settings.computer.workspaces.length, 1);
    assert.equal(settings.computer.workspaces[0].root, workspace);
    report.steps.folders = "PASS";
    report.currentStep = "connection";
    await save();
    await page.getByRole("button", { name: "Continue", exact: true }).click();
    await page
      .getByLabel("Tunnel ID", { exact: true })
      .fill("tunnel_farol_setup_fixture");
    await page
      .getByLabel("Key", { exact: true })
      .fill("farol-e2e-runtime-key-0002");
    await connectMac(page);
    report.steps.connection = "PASS";
    report.currentStep = "attachment";
    await save();
    await page.getByRole("button", { name: "Continue", exact: true }).click();
    await page.getByRole("textbox", { name: "ChatGPT app name" }).fill(appName);
    await page.getByRole("textbox", { name: "ChatGPT app name" }).blur();
    await page
      .getByRole("button", { name: "Save app name", exact: true })
      .click();
    await poll(
      () => readSetupSettings(page),
      (v) => v.connectors.secureMcp.chatgptApp?.name === appName,
      "SETUP_APP_NAME_NOT_SAVED",
    );
    let finish = page.getByRole("button", {
      name: `Start using ${productName}`,
      exact: true,
    });
    assert.equal(await finish.count(), 0);
    const testAction = page.getByRole("button", {
      name: "Test in ChatGPT",
      exact: true,
    });
    assert.equal(await testAction.count(), 1);
    assert.equal(
      await page
        .locator(".setup-wizard-footer")
        .getByRole("button", { name: "Test in ChatGPT", exact: true })
        .count(),
      1,
    );
    if (scenario === "happy") {
      const originalViewport = await page.evaluate(() => ({
        width: innerWidth,
        height: innerHeight,
      }));
      await page.setViewportSize({ width: 320, height: 720 });
      await testAction.scrollIntoViewIfNeeded();
      const box = await testAction.boundingBox();
      assert.ok(
        box && box.x >= 0 && box.x + box.width <= 320,
        "SETUP_FOOTER_OVERFLOW_320",
      );
      await testAction.focus();
      await page.keyboard.press("Shift+Tab");
      assert.equal(
        await page
          .locator(".setup-wizard-footer")
          .getByRole("button", { name: "Previous step", exact: true })
          .evaluate((element) => document.activeElement === element),
        true,
      );
      await page.keyboard.press("Tab");
      assert.equal(
        await testAction.evaluate(
          (element) => document.activeElement === element,
        ),
        true,
      );
      report.footer320 = {
        viewport: "Chromium device metrics, not native Mac window sizing",
        box,
        keyboard: "Previous step then Test",
      };
      await page.setViewportSize(originalViewport);
    }
    await testAction.focus();
    assert.equal(
      await testAction.evaluate(
        (element) => document.activeElement === element,
      ),
      true,
    );
    let held = null;
    const preservedOwner =
      scenario === "happy"
        ? await application.evaluate(async ({ webContents }, origin) => {
            const candidates = webContents.getAllWebContents().filter((c) => {
              try {
                return new URL(c.getURL()).origin === origin;
              } catch {
                return false;
              }
            });
            if (candidates.length !== 1) throw Error("OWNER_CHAT_AMBIGUOUS");
            const owner = candidates[0];
            await owner.executeJavaScript(
              "document.getElementById('prompt-textarea').innerText = 'unsent fixture draft'",
            );
            return { id: owner.id, url: owner.getURL() };
          }, new URL(fixture.url).origin)
        : null;
    if (preservedOwner) {
      // Farol never leaves, sends or clears what the owner has typed.
      heldPresses = 1;
      await testAction.click();
      held = await poll(
        settledPing,
        (v) => v !== null,
        "SETUP_DRAFT_PRESS_UNSETTLED",
      );
      assert.equal(held.outcome, "refused");
      assert.equal(held.code, "CHATGPT_COMPOSER_DRAFT_PRESENT");
      assert.equal(sendCount, 0);
      const draft = (clear) =>
        application.evaluate(
          ({ webContents }, { id, clear }) => {
            const owner = webContents.fromId(id);
            return owner.executeJavaScript(
              `(() => { const field = document.getElementById('prompt-textarea');
                const text = field.innerText; if (${clear}) field.innerText = ''; return text; })()`,
            );
          },
          { id: preservedOwner.id, clear },
        );
      assert.deepEqual(
        await application.evaluate(({ webContents }, id) => {
          const owner = webContents.fromId(id);
          return owner && { id: owner.id, url: owner.getURL() };
        }, preservedOwner.id),
        preservedOwner,
        "REFUSED_PRESS_LEFT_THE_DRAFT",
      );
      assert.equal(await draft(true), "unsent fixture draft");
      report.draftHeldPing = "PASS";
      await page
        .getByRole("button", { name: "Back to setup", exact: true })
        .click();
    }
    await testAction.click();
    if (scenario === "wrong-app") {
      const settled = await poll(
        settledPing,
        (v) => v !== null,
        "SETUP_NEGATIVE_ORIGINAL_UNSETTLED",
        75000,
      );
      report.pingOperation = {
        id: settled.lifecycle.id,
        outcome: settled.outcome,
        code: settled.code,
      };
      assert.equal(settled.outcome, "refused");
      settings = await readSetupSettings(page);
      assert.equal(settings.connectors.secureMcp.confirmed, null);
      assert.equal(sendCount, 0);
      await page
        .getByRole("button", { name: "Back to setup", exact: true })
        .click();
      assert.equal(await finish.count(), 0);
      report.steps.attachment = "EXPECTED BLOCK";
      report.finalState = "Setup blocked";
      report.sendCount = sendCount;
      await quit();
      report.status = "passed-fixture-negative";
      return {
        scenario,
        status: report.status,
        report: path.join(output, "report.json"),
      };
    }
    if (scenario === "late-call") {
      const ping = await poll(
        settledPing,
        (v) => v !== null,
        "SETUP_LATE_CALL_PING_UNSETTLED",
        75000,
      );
      assert.equal(ping.outcome, "done");
      await page
        .getByRole("button", { name: "Back to setup", exact: true })
        .click();
      await page
        .getByText(/^Sent\. This step completes when ChatGPT calls /u)
        .waitFor();
      assert.equal(await finish.count(), 0);
      assert.equal(sendCount, 1);
      // Nothing is pressed from here on: the window hears of the call.
      await callFarol();
    }
    await poll(
      () => readSetupSettings(page),
      (v) => v.connectors.secureMcp.confirmed !== null,
      "SETUP_CALL_NOT_CONFIRMED",
      30000,
    );
    if (preservedOwner) {
      const sent = await poll(
        settledPing,
        (v) => v !== null && v.lifecycle.id !== held.lifecycle.id,
        "SETUP_SECOND_PRESS_UNSETTLED",
      );
      assert.equal(sent.outcome, "done");
      const preserved = await application.evaluate(
        async ({ webContents, BrowserWindow }, expected) => {
          const owner = webContents.fromId(expected.id);
          return {
            url: owner?.getURL(),
            windows: BrowserWindow.getAllWindows().length,
            visibleWindows: BrowserWindow.getAllWindows().filter((w) =>
              w.isVisible(),
            ).length,
            focusedWindows: BrowserWindow.getAllWindows().filter((w) =>
              w.isFocused(),
            ).length,
          };
        },
        preservedOwner,
      );
      assert.notEqual(
        preserved.url,
        preservedOwner.url,
        "CHECK_DID_NOT_NAVIGATE_BROWSER",
      );
      assert.equal(preserved.visibleWindows, 0, "CHECK_WINDOW_BECAME_VISIBLE");
      assert.equal(preserved.focusedWindows, 0, "CHECK_WINDOW_STOLE_FOCUS");
      assert.equal(preserved.windows, 1, "CHECK_CREATED_SECOND_WINDOW");
      report.connectionCheckUsesRetainedBrowser = true;
      // The check replaces its page, so a second address gives the same view a
      // history. Back and Forward travel it before the window's own places.
      const further = new URL(preserved.url);
      further.searchParams.set("visit", "2");
      await application.evaluate(
        ({ webContents }, { id, url }) => webContents.fromId(id).loadURL(url),
        { id: preservedOwner.id, url: further.href },
      );
      for (const [name, expected] of [
        ["Back", preserved.url],
        ["Forward", further.href],
      ]) {
        await page.getByRole("button", { name, exact: true }).click();
        await poll(
          () =>
            application.evaluate(
              ({ webContents }, id) => webContents.fromId(id)?.getURL(),
              preservedOwner.id,
            ),
          (url) => url === expected,
          `BROWSER_${name.toUpperCase()}_DID_NOT_RETURN`,
        );
      }
      report.browserBackForward = "PASS";
    }
    if (scenario !== "late-call")
      await page
        .getByRole("button", { name: "Back to setup", exact: true })
        .click();
    await page.getByText("✓ Everything works", { exact: true }).waitFor();
    assert.equal(sendCount, 1);
    // Current Setup completes once its checks are confirmed.
    // The completed step keeps its own test button and offers no second
    // Finish write; the sidebar leads on.
    await poll(
      () => readSetupSettings(page),
      (v) => v.setup.journey.dismissed === true,
      "AUTO_SETUP_COMPLETION_NOT_SAVED",
    );
    assert.equal(await finish.count(), 0);
    report.steps.attachment = "PASS";
    if (scenario === "renamed-app") {
      const replacement = "Changed Setup Fixture";
      await page
        .getByRole("textbox", { name: "ChatGPT app name" })
        .fill(replacement);
      await page
        .getByRole("button", { name: "Save app name", exact: true })
        .click();
      const changed = await poll(
        () => readSetupSettings(page),
        (v) => v.connectors.secureMcp.chatgptApp?.name === replacement,
        "SETUP_STALE_CHANGE_NOT_SAVED",
      );
      assert.equal(changed.connectors.secureMcp.confirmed, null);
      assert.equal(changed.setup.journey.dismissed, true);
      assert.equal(await finish.count(), 0);
      assert.equal(sendCount, 1);
      report.finalState = "Renamed app unconfirmed";
      report.sendCount = sendCount;
      await quit();
      report.status = "passed-fixture-negative";
      return {
        scenario,
        status: report.status,
        report: path.join(output, "report.json"),
      };
    }
    await page
      .locator(".rail")
      .getByRole("button", { name: "Home", exact: true })
      .click();
    await poll(
      () => readSetupSettings(page),
      (v) => v.setup.journey.dismissed === true,
      "SETUP_FINISH_NOT_SAVED",
    );
    assert.equal(
      await page
        .locator('.rail [aria-label="Home"]')
        .getAttribute("aria-current"),
      "page",
    );
    report.finalState = "Home";
    report.sendCount = sendCount;
    await save();
    if (repeatAfterFinish) {
      const beforeRepeat = await readSetupSettings(page);
      const oldOperation = await settledPing();
      await page
        .locator(".rail")
        .getByRole("button", { name: "ChatGPT", exact: true })
        .click();
      const repeat = page
        .locator(".toolbar")
        .getByRole("button", { name: "Ping", exact: true });
      await repeat.waitFor();
      await repeat.evaluate((button) => {
        button.click();
        button.click();
      });
      const operation = await poll(
        settledPing,
        (v) => v !== null && v.lifecycle.id !== oldOperation.lifecycle.id,
        "REPEAT_OPERATION_NOT_SETTLED",
        75000,
      );
      assert.equal(operation.outcome, "done");
      const renewed = await readSetupSettings(page);
      assert.deepEqual(
        renewed.connectors.secureMcp.confirmed,
        beforeRepeat.connectors.secureMcp.confirmed,
      );
      assert.equal(sendCount, 2);
      assert.equal(renewed.setup.journey.dismissed, true);
      report.repeatConnectionTest = {
        status: "PASS",
        doubleClickSyntheticSendCount: 1,
        totalSyntheticSends: sendCount,
        liveSends: 0,
      };
      await page
        .locator(".rail")
        .getByRole("button", { name: "Home", exact: true })
        .click();
      await page.locator('[data-home-view="overview"]').waitFor();
      await save();
    }
    if (finishReopen) {
      assert.equal(settings.general.openAtLaunch, "home");
      const completed = await page.evaluate(async () => {
        const b = await window.farol.bootstrap();
        return {
          profileId: b.chatHistoryContext?.profileId,
          backendGeneration: b.chatHistoryContext?.backendGeneration,
        };
      });
      report.finish = {
        dismissed: true,
        profileId: completed.profileId,
        syntheticSendCount: sendCount,
        liveSendCount: 0,
      };
      const confirmed = (await readSetupSettings(page)).connectors.secureMcp
        .confirmed;
      await quit();
      let previousBackend = completed.backendGeneration;
      for (const ordinal of [1, 2]) {
        // The original automatic completion is the only setup transition. Reopen the
        // same private profile. The confirmation stands over a restart and a
        // rebuild; nothing is sent and the harness never presses Test.
        if (rebuildReopen && ordinal === 2) {
          const before = build.identity.buildId;
          const builder = spawn(
            process.execPath,
            ["tooling/dev.mjs", "--check"],
            {
              cwd: root,
              env: process.env,
              stdio: ["ignore", "pipe", "pipe"],
            },
          );
          const log = [];
          for (const stream of [builder.stdout, builder.stderr])
            stream.on("data", (chunk) => log.push(chunk));
          const [code, signal] = await bounded(
            once(builder, "close"),
            "AUTO_HOME_REBUILD_UNKNOWN",
            180000,
          );
          await fs.writeFile(
            path.join(output, "rebuild.log"),
            Buffer.concat(log),
          );
          assert.equal(code, 0, "AUTO_HOME_REBUILD_FAILED");
          assert.equal(signal, null);
          build = await qualifyGoBuild(buildRoot, source);
          image = await qualifyDevImage(root, build.identity.buildId);
          assert.notEqual(
            build.identity.buildId,
            before,
            "AUTO_HOME_BUILD_NOT_RENEWED",
          );
          report.rebuild = {
            source: source.commit,
            before,
            after: build.identity.buildId,
            image,
          };
          await save();
        }
        const childAdmission = await assertNativePreviewAdmission(undefined, {
          profileRoot: home,
          proof,
          launchOptions,
          fixture: fixture.server,
          auxiliaryRoot: auxiliary,
          previous: admission,
        });
        await qualifyGoBuild(buildRoot, source);
        assert.deepEqual(
          await qualifyDevImage(root, build.identity.buildId),
          image,
        );
        application = await _electron.launch(launchOptions);
        const child = application.process();
        report.pid = child.pid;
        terminal = once(child, "exit");
        closed = once(child, "close");
        quitAttempted = false;
        let stderr = "";
        child.stderr.on("data", (chunk) => {
          assert(
            stderr.length + chunk.length <= 131072,
            "AUTO_HOME_OUTPUT_LIMIT",
          );
          stderr += chunk.toString("utf8");
        });
        page = await application.firstWindow();
        await poll(
          () =>
            fs
              .readFile(path.join(home, ".farol-startup-stage"), "utf8")
              .catch((e) => {
                if (e.code === "ENOENT") return "";
                throw e;
              }),
          (v) => v.trim() === "startup-complete",
          "AUTO_HOME_STARTUP_NOT_COMPLETE",
          30000,
        );
        const outcome = await poll(
          () => parseOwnerLaunchResult(stderr),
          (v) => v !== null,
          "AUTO_HOME_RESULT_MISSING",
        );
        assert.equal(
          outcome,
          "primary-started",
          "AUTO_HOME_NOT_PRIMARY_STARTED",
        );
        const paths = await application.evaluate(({ app, BrowserWindow }) => ({
          pid: process.pid,
          home: app.getPath("home"),
          userData: app.getPath("userData"),
          sessionData: app.getPath("sessionData"),
          temp: app.getPath("temp"),
          windows: BrowserWindow.getAllWindows().map((w) => ({
            visible: w.isVisible(),
            focused: w.isFocused(),
          })),
        }));
        admission = await recheckNativePreviewIsolation(
          childAdmission,
          paths,
          child,
        );
        assert.equal(paths.userData, userData);
        await waitForReactShell(page);
        await page.locator('[data-home-view="overview"]').waitFor();
        await page
          .getByRole("heading", { name: "Home", exact: true })
          .waitFor();
        await poll(
          () =>
            page.evaluate(
              (expectedTitle) => ({
                warning:
                  document.querySelector(".home-health-warning") !== null,
                checking:
                  document.querySelector(".home-connection-progress") !== null,
                confirmed:
                  document.querySelector(
                    '.home-status-card[aria-label="Connection status"] h2',
                  )?.textContent === expectedTitle,
              }),
              "Connected",
            ),
          (value) => !value.warning && !value.checking && value.confirmed,
          "AUTO_HOME_RENDERER_CHECK_UNSETTLED",
          30000,
        );
        const observed = await page.evaluate(async () => {
          const b = await window.farol.bootstrap();
          return {
            buildId: b.build.buildId,
            profileId: b.chatHistoryContext?.profileId,
            backendGeneration: b.chatHistoryContext?.backendGeneration,
            runtimeState: b.runtimeState,
            confirmed: b.configuration.settings.connectors.secureMcp.confirmed,
            homeHealthWarning:
              document.querySelector(".home-health-warning") !== null,
            finishSetupCard:
              document.querySelector(".home-setup-card") !== null,
            setupBadge: document
              .querySelector('.rail [aria-label="Setup"]')
              ?.getAttribute("title"),
            journeyDismissed: b.configuration.settings.setup.journey.dismissed,
            openAtLaunch: b.configuration.settings.general.openAtLaunch,
            rendererReady: document.querySelector("main.stage") !== null,
            startupRoute: document.querySelector('[data-home-view="overview"]')
              ? "home"
              : "other",
            route: document.querySelector('[data-home-view="overview"]')
              ? "home"
              : "other",
            recovery: document.body.textContent.includes(
              "Your previous session needs recovery",
            ),
          };
        });
        const witness = automaticHomeWitness(
          {
            buildId: build.identity.buildId,
            profileId: completed.profileId,
            previousBackendGeneration: previousBackend,
          },
          { ...observed, outcome, homeNavigationUsed: false },
        );
        assert.deepEqual(
          observed.confirmed,
          confirmed,
          "AUTO_HOME_CONFIRMATION_LOST",
        );
        assert.equal(
          observed.homeHealthWarning,
          false,
          "AUTO_HOME_STALE_LIVE_WARNING",
        );
        assert.equal(
          observed.finishSetupCard,
          false,
          "AUTO_HOME_REPEATS_SETUP",
        );
        assert.equal(sendCount, 1, "AUTO_HOME_SENT_AGAIN");
        await page.screenshot({
          path: path.join(output, `automatic-home-${ordinal}.png`),
        });
        const lifetime = {
          ordinal,
          pid: child.pid,
          witness,
          liveHealth: {
            confirmed: observed.confirmed !== null,
            warning: observed.homeHealthWarning,
            setupBadge: observed.setupBadge,
          },
        };
        report.postFinishHome.push(lifetime);
        await quit();
        lifetime.quit = report.quit;
        lifetime.terminal = report.terminal;
        previousBackend = observed.backendGeneration;
        await save();
      }
      report.status = "passed-fixture-finish-reopen";
      return {
        scenario,
        status: report.status,
        report: path.join(output, "report.json"),
      };
    }
    // Exercise the existing production Disconnect action once after completed
    // Setup. Observe the same stop; never reconnect or send another message.
    await setupStep(page, "connection");
    const stopped = await disconnectMac(page);
    assert.equal(stopped.connectors.secureMcp.runtime, null);
    assert.notEqual(stopped.connectors.secureMcp.confirmed, null);
    await page
      .locator('.setup-page[data-setup-step="connection"]')
      .getByRole("button", { name: "Connect", exact: true })
      .waitFor({ state: "visible" });
    assert.equal(
      await page
        .getByRole("button", { name: "Disconnect", exact: true })
        .count(),
      0,
    );
    assert.equal(sendCount, expectedFinalSends);
    const observation = await poll(
      () => page.evaluate(() => window.farol.bootstrap()),
      (value) => value.connectionStatus?.state === "stopped",
      "SETUP_DISCONNECT_STATUS_NOT_STOPPED",
    );
    report.disconnect = {
      clicks: 1,
      runtime: null,
      state: observation.connectionStatus.state,
      label: observation.connectionStatus.label,
      sendCount,
    };
    await setupStep(page, "attachment");
    const completedTest = page
      .locator(
        '.setup-page[data-setup-step="attachment"] .connection-test-control',
      )
      .getByRole("button", {
        name: "Test in ChatGPT",
        exact: true,
      });
    assert.equal(
      await completedTest.count(),
      1,
      "COMPLETED_CONNECTION_TEST_MISSING",
    );
    assert.equal((await readSetupSettings(page)).setup.journey.dismissed, true);
    assert.equal(sendCount, expectedFinalSends);
    report.sendCount = sendCount;
    report.completedConnectionReview = {
      testVisible: true,
      completionPreserved: true,
    };
    await save();
    await quit();
    report.status = "passed-fixture-setup";
  } catch (error) {
    report.status = "failed";
    // This runner owns a synthetic-only profile: bounded framework diagnostics
    // cannot contain real account, key, prompt or workspace data.
    report.failureDetail = String(error?.message ?? "").slice(0, 1024);
    report.error = /^[A-Z0-9_:.-]{1,100}$/u.test(error?.message ?? "")
      ? error.message
      : "SETUP_JOURNEY_FAILED";
    process.exitCode = 1;
  } finally {
    for (const peer of peers) {
      try {
        await closePeer(peer);
      } catch {
        report.cleanup = "retained";
        process.exitCode = 1;
      }
    }
    if (application && !quitAttempted && userData) {
      try {
        await quit();
      } catch (error) {
        report.cleanup = "retained";
        report.cleanupError = /^[A-Z0-9_:.-]{1,100}$/u.test(
          error?.message ?? "",
        )
          ? error.message
          : "SETUP_CLEANUP_FAILED";
        process.exitCode = 1;
      }
    }
    await stopChatGptFixture(fixture);
    await save();
    process.stdout.write(
      JSON.stringify({
        status: report.status,
        report: path.join(output, "report.json"),
        error: report.error,
      }) + "\n",
    );
  }

  return {
    scenario,
    status: report.status,
    report: path.join(output, "report.json"),
  };
}

const matrix = [];
for (const scenario of finishReopen || repeatAfterFinish
  ? ["happy"]
  : ["happy", "wrong-app", "renamed-app", "late-call"]) {
  const result = await runScenario(scenario);
  matrix.push(result);
  if (result.status === "failed" || process.exitCode) break;
}
const matrixOutput = path.join(
  root,
  "_output/evidence/setup-journey",
  `matrix-${randomUUID()}`,
);
await fs.mkdir(matrixOutput, { recursive: true, mode: 0o700 });
const matrixReport = {
  status:
    matrix.length === (finishReopen || repeatAfterFinish ? 1 : 4) &&
    !process.exitCode
      ? finishReopen
        ? "passed-fixture-finish-reopen"
        : "passed-fixture-setup-matrix"
      : "failed",
  source,
  buildId: build.identity.buildId,
  cases: matrix,
  liveProvider: "NOT RUN",
  installed: "NOT RUN",
};
await fs.writeFile(
  path.join(matrixOutput, "report.json"),
  JSON.stringify(matrixReport, null, 2) + "\n",
  { mode: 0o600 },
);
process.stdout.write(
  JSON.stringify({
    status: matrixReport.status,
    report: path.join(matrixOutput, "report.json"),
  }) + "\n",
);
